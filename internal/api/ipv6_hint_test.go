package api

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestIPv6HintOnlyWhenNothingButIPv6Reaches(t *testing.T) {
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "v6.example.test":
			return []net.IPAddr{{IP: net.ParseIP("2001:db8::8")}}, nil
		case "dual.example.test":
			return []net.IPAddr{{IP: net.ParseIP("2001:db8::8")}, {IP: net.ParseIP("198.51.100.8")}}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	s := &Server{}
	s.Config.Listen = "0.0.0.0:18561"
	s.Packaged = true
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://v6.example.test:18561", true},
		{"http://[2001:db8::8]:18561", true},
		{"https://dual.example.test", false},
		{"http://198.51.100.8:18561", false},
		{"https://missing.example.test", false},
		{"", false},
	} {
		got := s.ipv6Hint(t.Context(), tc.url)
		if (got != "") != tc.want {
			t.Errorf("%q: %q", tc.url, got)
		}
		if got != "" && !strings.Contains(got, "应用设置") {
			t.Errorf("packaged hint should point to the app settings: %q", got)
		}
	}
	s.Config.Listen = "[::]:18561"
	if got := s.ipv6Hint(t.Context(), "https://v6.example.test"); got != "" {
		t.Errorf("listening on IPv6 already: %q", got)
	}
	s.Config.Listen, s.Packaged = "0.0.0.0:18561", false
	if got := s.ipv6Hint(t.Context(), "https://v6.example.test"); !strings.Contains(got, "TRACKFERRY_LISTEN") {
		t.Errorf("docker hint should name the setting: %q", got)
	}
}
