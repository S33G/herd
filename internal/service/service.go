// Package service writes the user-service definition that starts the
// Herd daemon at login: a launchd agent on macOS, a systemd user unit on
// Linux and a Task Scheduler task on Windows. It only produces files and
// the command to enable them; turning the service on is left to the user.
package service

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"
)

// Unit is a service definition and where it goes.
type Unit struct {
	Path    string
	Content []byte
	// Enable is the command that turns the service on.
	Enable string
}

// Label is the launchd label and the Windows task name.
const Label = "dev.herd.daemon"

// For returns the unit for goos that runs binary as the daemon with the
// given Herd home. userHome is the user's home folder.
func For(goos, binary, herdHome, userHome string) (Unit, error) {
	data := map[string]string{"Bin": binary, "Home": herdHome, "Label": Label}
	switch goos {
	case "darwin":
		path := filepath.Join(userHome, "Library", "LaunchAgents", Label+".plist")
		return render(path, launchd, data, "launchctl bootstrap gui/$(id -u) "+path)
	case "linux":
		data["BinQ"] = systemdQuote(binary)
		data["EnvQ"] = systemdQuote("HERD_HOME=" + herdHome)
		return render(filepath.Join(userHome, ".config", "systemd", "user", "herd.service"), systemd, data,
			"systemctl --user daemon-reload && systemctl --user enable --now herd")
	case "windows":
		path := filepath.Join(herdHome, "herd-task.xml")
		return render(path, schtasks, data, `schtasks /Create /TN Herd /XML "`+path+`"`)
	default:
		return Unit{}, fmt.Errorf("no user service for %s; run `herd daemon` yourself", goos)
	}
}

func render(path, tmpl string, data map[string]string, enable string) (Unit, error) {
	t := template.Must(template.New("unit").Funcs(template.FuncMap{"x": xmlEscape}).Parse(tmpl))
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return Unit{}, err
	}
	return Unit{Path: path, Content: buf.Bytes(), Enable: enable}, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + r.Replace(s) + `"`
}

const launchd = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>{{x .Label}}</string>
	<key>ProgramArguments</key>
	<array>
		<string>{{x .Bin}}</string>
		<string>daemon</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HERD_HOME</key>
		<string>{{x .Home}}</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>StandardErrorPath</key>
	<string>{{x .Home}}/daemon.log</string>
</dict>
</plist>
`

const systemd = `[Unit]
Description=Herd daemon

[Service]
ExecStart={{.BinQ}} daemon
Environment={{.EnvQ}}
Restart=on-failure

[Install]
WantedBy=default.target
`

const schtasks = `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>Herd daemon</Description></RegistrationInfo>
  <Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>
  </Settings>
  <Actions>
    <Exec>
      <Command>{{x .Bin}}</Command>
      <Arguments>daemon --home &quot;{{x .Home}}&quot;</Arguments>
    </Exec>
  </Actions>
</Task>
`
