package library

import (
	"context"
	"maps"
	"strings"
)

// ScopedFolderID isolates local rules. The public ID stays compatible with
// existing clients and with the offline folder tree.
func ScopedFolderID(id, root string) string {
	if root != "" && (strings.HasPrefix(id, "fld:files:") || id == FolderRootAll) {
		return id + "@" + root
	}
	return id
}

func ActiveFolderID(stored, root string) (string, bool) {
	id, _, _ := strings.Cut(stored, "@")
	return id, ScopedFolderID(id, root) == stored
}

func (l *Library) SetRandomRules(paths map[string]bool, folders map[string][]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.randomExcluded, l.randomExcludedFolders = paths, folders
	l.randomRevision++
	l.randomCache.index = nil
}
func (l *Library) SetRandomExcluded(paths map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.randomExcluded = maps.Clone(paths)
	l.randomRevision++
	l.randomCache.index = nil
}
func (l *Library) SetRandomExcludedFolders(ids map[string]bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.randomExcludedFolders = make(map[string][]string, len(ids))
	for id, on := range ids {
		if on {
			l.randomExcludedFolders[ScopedFolderID(id, l.idx.listRoot)] = nil
		}
	}
	l.randomRevision++
	l.randomCache.index = nil
}

func (l *Library) randomBlocked(x *index) map[int]bool {
	l.mu.RLock()
	rev := l.randomRevision
	if l.randomCache.index == x && l.randomCache.revision == rev {
		out := l.randomCache.blocked
		l.mu.RUnlock()
		return out
	}
	paths, folders := l.randomExcluded, l.randomExcludedFolders
	l.mu.RUnlock()
	out := make(map[int]bool, len(paths))
	block := func(path string) {
		if i, ok := x.listIndex(path); ok {
			out[i] = true
		}
	}
	for p := range paths {
		block(p)
	}
	for key, refs := range folders {
		id, active := ActiveFolderID(key, x.listRoot)
		if !active {
			continue
		}
		if ft := x.folderTree(); ft.nodes[id] != nil {
			for _, idx := range ft.subtree(ft.nodes[id]) {
				out[idx] = true
			}
		} else {
			for _, p := range refs {
				block(p)
			}
		}
	}
	l.mu.Lock()
	if l.idx == x && l.randomRevision == rev {
		l.randomCache.index, l.randomCache.revision, l.randomCache.blocked = x, rev, out
	}
	l.mu.Unlock()
	return out
}

func (l *Library) randomMusic(x *index) []int {
	blocked := l.randomBlocked(x)
	order := l.Sources(context.Background()).Order
	rank := rankOf(order)
	for _, source := range order {
		if server := l.ServerKind(source); server != nil && !server.Ready() {
			rank[source] = len(order) + 1
		}
	}
	best := len(rank) + 1
	var all []int
	for i, t := range x.rows {
		if blocked[i] {
			continue
		}
		source := l.sourceOf(t)
		sourceRank, known := rank[source]
		if !known {
			sourceRank = len(rank)
		}
		if sourceRank < best {
			all, best = all[:0], sourceRank
		}
		if sourceRank == best {
			all = append(all, i)
		}
	}
	return all
}
