using System.Diagnostics;
using System.Numerics;
using Microsoft.UI.Composition;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Hosting;
using Microsoft.UI.Xaml.Media;
using TrackFerry.CoreBridge.Models;
using TrackFerry.Desktop.Services;
using Windows.Foundation;
using Windows.UI;
using Windows.UI.ViewManagement;

namespace TrackFerry.Desktop.Controls;

/// <summary>
/// 三行倾斜的封面墙，中间行反向。悬停暂停并显示专辑信息，点击进入详情。
/// </summary>
public sealed class AlbumWallControl : UserControl
{
    private const double TileSize = 112;
    private const double TileGap = 14;
    private const int RowCount = 3;

    private readonly Grid _clipViewport;
    private readonly StackPanel _tiltedRowsHost;
    private readonly List<WallRowState> _rows = new();
    private readonly UISettings _settings = new();
    private readonly List<AlbumItem> _expanded = new();
    private double _builtScale;
    private XamlRoot? _watchedRoot;
    private AlbumWallMotion _motion = new();
    private FramePacer _pacer;
    private long _lastFrame;
    private bool _rendering;
    private bool _hovered;

    private sealed class WallRowState(Visual visual, UIElement secondCopy, bool reverse)
    {
        public Visual Visual { get; } = visual;
        public UIElement SecondCopy { get; } = secondCopy;
        public bool Reverse { get; } = reverse;
        public float LastX { get; set; } = float.NaN;
    }

    public event EventHandler<AlbumItem>? AlbumClicked;

    public AlbumWallControl()
    {
        _tiltedRowsHost = new StackPanel
        {
            Spacing = TileGap,
            HorizontalAlignment = HorizontalAlignment.Stretch,
            RenderTransformOrigin = new Point(0.5, 0.5),
            RenderTransform = new CompositeTransform
            {
                Rotation = AlbumWallMotion.Tilt,
                ScaleX = AlbumWallMotion.Zoom,
                ScaleY = AlbumWallMotion.Zoom
            }
        };

        _clipViewport = new Grid
        {
            Height = TileSize * RowCount + TileGap * (RowCount - 1) + 46,
            Padding = new Thickness(0, 22, 0, 24),
            HorizontalAlignment = HorizontalAlignment.Stretch,
            Background = new SolidColorBrush(Color.FromArgb(0, 0, 0, 0)),
            Children = { _tiltedRowsHost }
        };

        _clipViewport.SizeChanged += (_, _) =>
        {
            _clipViewport.Clip = new RectangleGeometry
            {
                Rect = new Rect(0, 0, Math.Max(0, _clipViewport.ActualWidth), _clipViewport.Height)
            };
        };

        _clipViewport.PointerEntered += (_, _) => { _hovered = true; Stop(); };
        _clipViewport.PointerExited += (_, _) => { _hovered = false; Start(); };

        Content = _clipViewport;

        Loaded += OnLoaded;
        Unloaded += OnUnloaded;
    }

    private void OnLoaded(object sender, RoutedEventArgs e)
    {
        _settings.AnimationsEnabledChanged += OnMotionPreferenceChanged;
        AttachRootWatcher();
        var scale = XamlRoot?.RasterizationScale ?? 1.0;
        if (_expanded.Count > 0 && Math.Abs(scale - _builtScale) > 0.01)
        {
            RebuildRows(scale);
        }
        Start();
    }

    private void OnUnloaded(object sender, RoutedEventArgs e)
    {
        _settings.AnimationsEnabledChanged -= OnMotionPreferenceChanged;
        Stop();
        _hovered = false;
        DetachRootWatcher();
    }

    private void AttachRootWatcher()
    {
        if (ReferenceEquals(_watchedRoot, XamlRoot)) return;
        DetachRootWatcher();
        _watchedRoot = XamlRoot;
        if (_watchedRoot is not null)
        {
            _watchedRoot.Changed += OnXamlRootChanged;
        }
    }

    private void DetachRootWatcher()
    {
        if (_watchedRoot is not null)
        {
            _watchedRoot.Changed -= OnXamlRootChanged;
            _watchedRoot = null;
        }
    }

    private void OnXamlRootChanged(XamlRoot sender, XamlRootChangedEventArgs args)
    {
        var scale = sender.RasterizationScale;
        if (_expanded.Count > 0 && Math.Abs(scale - _builtScale) > 0.01)
        {
            RebuildRows(scale);
        }
    }

    public void SetAlbums(IReadOnlyList<AlbumItem> albums, bool shuffle = false)
    {
        Stop();
        _motion = new AlbumWallMotion();
        _expanded.Clear();
        _tiltedRowsHost.Children.Clear();
        _rows.Clear();
        if (albums.Count == 0) return;

        var source = shuffle ? albums.OrderBy(_ => Random.Shared.Next()).ToList() : albums.ToList();
        while (_expanded.Count < 30)
        {
            _expanded.AddRange(source);
        }

        RebuildRows(XamlRoot?.RasterizationScale ?? 1.0);
        Start();
    }

    private void RebuildRows(double dpiScale)
    {
        _builtScale = dpiScale;
        _tiltedRowsHost.Children.Clear();
        _rows.Clear();
        if (_expanded.Count == 0) return;

        // 按 1.6x 物理尺寸做 WIC 预降采样：既低于 2.0x 避免无 Mipmap 高频闪烁，又留足余量抵消 -2.2° 旋转与悬停放大的二次插值发软。
        var decodePx = Math.Clamp((int)Math.Round(TileSize * AlbumWallMotion.Zoom * dpiScale * 1.6), 180, 480);

        for (var r = 0; r < RowCount; r++)
        {
            var rowAlbums = _expanded.Where((_, idx) => idx % RowCount == r).ToList();
            if (rowAlbums.Count == 0) continue;

            // 两份无缝拼接共用同一份预降采样纹理，减少一半解码与显存开销。
            var covers = new ImageSource?[rowAlbums.Count];
            for (var i = 0; i < rowAlbums.Count; i++)
            {
                covers[i] = BrandAssets.CoverFor(rowAlbums[i].CoverUri, rowAlbums[i].Title, r * 11 + i, decodePixelWidth: decodePx);
            }

            var strip = new StackPanel
            {
                Orientation = Orientation.Horizontal,
                Spacing = TileGap,
                Height = TileSize,
                HorizontalAlignment = HorizontalAlignment.Left
            };
            ElementCompositionPreview.SetIsTranslationEnabled(strip, true);
            var visual = ElementCompositionPreview.GetElementVisual(strip);
            visual.Properties.InsertVector3("Translation", Vector3.Zero);

            // 两份首尾拼接实现零接缝循环流动
            for (var copy = 0; copy < 2; copy++)
            {
                for (var i = 0; i < rowAlbums.Count; i++)
                {
                    strip.Children.Add(BuildTile(rowAlbums[i], covers[i]));
                }
            }

            var rowContainer = new Grid
            {
                Height = TileSize,
                HorizontalAlignment = HorizontalAlignment.Stretch,
                Children = { strip }
            };
            _tiltedRowsHost.Children.Add(rowContainer);

            _rows.Add(new WallRowState(visual, strip.Children[rowAlbums.Count], r % 2 == 1));
        }
    }

    private UIElement BuildTile(AlbumItem album, ImageSource? coverSource)
    {
        var overlayBg = new LinearGradientBrush
        {
            StartPoint = new Point(0.5, 0),
            EndPoint = new Point(0.5, 1)
        };
        overlayBg.GradientStops.Add(new GradientStop { Color = Color.FromArgb(0, 10, 14, 18), Offset = 0.25 });
        overlayBg.GradientStops.Add(new GradientStop { Color = Color.FromArgb(228, 10, 14, 18), Offset = 1.0 });

        var caption = new Border
        {
            Background = overlayBg,
            Padding = new Thickness(8, 6, 8, 7),
            VerticalAlignment = VerticalAlignment.Stretch,
            Opacity = 0,
            Child = new StackPanel
            {
                VerticalAlignment = VerticalAlignment.Bottom,
                Spacing = 1,
                Children =
                {
                    new TextBlock
                    {
                        Text = album.Title,
                        FontSize = 11.5,
                        FontWeight = Microsoft.UI.Text.FontWeights.SemiBold,
                        Foreground = new SolidColorBrush(Color.FromArgb(255, 246, 249, 251)),
                        TextTrimming = TextTrimming.CharacterEllipsis
                    },
                    new TextBlock
                    {
                        Text = album.ArtistName,
                        FontSize = 10,
                        Foreground = new SolidColorBrush(Color.FromArgb(205, 215, 224, 230)),
                        TextTrimming = TextTrimming.CharacterEllipsis
                    }
                }
            }
        };

        var root = new Grid { Width = TileSize, Height = TileSize };
        root.Children.Add(new Image
        {
            Source = coverSource,
            Stretch = Stretch.UniformToFill
        });
        root.Children.Add(caption);

        var tileTransform = new CompositeTransform();
        var tile = new Border
        {
            Width = TileSize,
            Height = TileSize,
            CornerRadius = new CornerRadius(12),
            RenderTransformOrigin = new Point(0.5, 0.5),
            RenderTransform = tileTransform,
            Child = root
        };

        tile.PointerEntered += (_, _) =>
        {
            caption.Opacity = 1.0;
            tileTransform.ScaleX = 1.13;
            tileTransform.ScaleY = 1.13;
            tileTransform.Rotation = -AlbumWallMotion.Tilt;
            Canvas.SetZIndex(tile, 20);
        };
        tile.PointerExited += (_, _) =>
        {
            caption.Opacity = 0.0;
            tileTransform.ScaleX = 1.0;
            tileTransform.ScaleY = 1.0;
            tileTransform.Rotation = 0.0;
            Canvas.SetZIndex(tile, 0);
        };
        tile.Tapped += (_, _) => AlbumClicked?.Invoke(this, album);
        return tile;
    }

    // 用户在系统里关掉「动画效果」时立刻停，打开时接着滚；不必等下次进页面。
    private void OnMotionPreferenceChanged(UISettings sender, object args)
        => DispatcherQueue.TryEnqueue(() =>
        {
            if (_settings.AnimationsEnabled) Start();
            else Stop();
        });

    private void Start()
    {
        if (_rendering || !IsLoaded || _hovered || _rows.Count == 0 || !_settings.AnimationsEnabled) return;
        _lastFrame = Stopwatch.GetTimestamp();
        _pacer.Reset();
        _rendering = true;
        CompositionTarget.Rendering += OnFrame;
    }

    private void Stop()
    {
        if (!_rendering) return;
        CompositionTarget.Rendering -= OnFrame;
        _rendering = false;
    }

    private void OnFrame(object? sender, object args)
    {
        var now = Stopwatch.GetTimestamp();
        var elapsed = Stopwatch.GetElapsedTime(_lastFrame, now).TotalSeconds;
        _lastFrame = now;
        // 144、240 Hz 的屏幕不必每次回调都挪，按播放页同样的节奏限帧（60～90 Hz 照常每帧）。
        if (!_pacer.Step(elapsed, out var step)) return;
        _motion.Advance(step);
        var dpiScale = XamlRoot?.RasterizationScale ?? 1;
        foreach (var row in _rows)
        {
            // 以第二份首张的实际排版位置为周期，包含非整数 DPI 下的间距取整。
            var period = row.SecondCopy.ActualOffset.X;
            if (period <= 0) continue;
            var (x, _) = _motion.Offset(period, row.Reverse, dpiScale);
            var fx = (float)x;
            if (row.LastX == fx) continue;
            row.LastX = fx;
            row.Visual.Properties.InsertVector3("Translation", new Vector3(fx, 0f, 0f));
        }
    }
}
