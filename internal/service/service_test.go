package service_test

import (
	"path/filepath"
	"strings"
	"testing"

	"herd/internal/service"
)

func TestUnitsRunTheDaemonAtLogin(t *testing.T) {
	cases := []struct {
		goos     string
		path     string
		contains []string
		enable   string
	}{
		{"darwin", filepath.FromSlash("/Users/sam/Library/LaunchAgents/dev.herd.daemon.plist"), []string{
			"<string>/opt/herd &amp; co/herd</string>", "<string>daemon</string>",
			"<key>RunAtLoad</key>", "<key>KeepAlive</key>", "<key>HERD_HOME</key>", "<string>/Users/sam/.herd</string>",
		}, "launchctl bootstrap"},
		{"linux", filepath.FromSlash("/Users/sam/.config/systemd/user/herd.service"), []string{
			`ExecStart="/opt/herd & co/herd" daemon`, "Restart=on-failure", `Environment="HERD_HOME=/Users/sam/.herd"`, "WantedBy=default.target",
		}, "systemctl --user enable --now herd"},
		{"windows", filepath.FromSlash("/Users/sam/.herd/herd-task.xml"), []string{
			"<Command>/opt/herd &amp; co/herd</Command>", "<Arguments>daemon --home &quot;/Users/sam/.herd&quot;</Arguments>", "<LogonTrigger>",
		}, "schtasks /Create"},
	}
	for _, tc := range cases {
		t.Run(tc.goos, func(t *testing.T) {
			u, err := service.For(tc.goos, "/opt/herd & co/herd", "/Users/sam/.herd", "/Users/sam")
			if err != nil {
				t.Fatal(err)
			}
			if u.Path != tc.path {
				t.Errorf("path = %s, want %s", u.Path, tc.path)
			}
			for _, want := range tc.contains {
				if !strings.Contains(string(u.Content), want) {
					t.Errorf("missing %q in:\n%s", want, u.Content)
				}
			}
			if !strings.Contains(u.Enable, tc.enable) {
				t.Errorf("enable hint %q lacks %q", u.Enable, tc.enable)
			}
		})
	}
}

func TestUnknownSystemsAreRefused(t *testing.T) {
	if _, err := service.For("plan9", "/bin/herd", "/h", "/u"); err == nil {
		t.Fatal("plan9 accepted")
	}
}
