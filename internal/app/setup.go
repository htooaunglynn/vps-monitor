package app

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"vps-monitor/internal/auth"
	"vps-monitor/internal/ingest"
	"vps-monitor/internal/setup"
)

const (
	configPath  = "/etc/vps-monitor/config.toml"
	setupDir    = "/etc/vps-monitor/setup"
	controlPath = "/run/vps-monitor-dashboard/control.sock"
)

//go:embed tunnel.service
var tunnelUnit []byte

// The installed script owns the installation lock across all wizard stages.
// The release installer can also run the same stages from private staging.
func setupCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 2 && args[1] == "template" && args[0] == "setup" {
		fmt.Fprintln(out, setup.Template())
		return nil
	}
	if len(args) == 4 && args[0] == "setup" && args[1] == "inspect" && args[2] == "--config" {
		c, err := ingest.Load(args[3])
		if err != nil {
			return err
		}
		if (c.Web.RPID != "" || c.Web.Origin != "") && (!setup.ValidHost(c.Web.RPID) || c.Web.Origin != "https://"+c.Web.RPID) {
			return errors.New("inconsistent dashboard identity")
		}
		return json.NewEncoder(out).Encode(map[string]any{"host": c.Web.RPID, "server": c.Server, "database": c.Database, "slack": c.Slack.Enabled, "users": len(c.Users.Services)+len(c.Users.Containers) > 0})
	}
	if args[0] == "uninstall" && !(len(args) == 1 || len(args) == 2 && args[1] == "--preview") {
		return errors.New("usage: sudo vps-monitor uninstall [--preview]")
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("use a trusted administrator terminal on the installed Arch Linux VPS")
	}
	if len(args) == 1 || len(args) == 2 && (args[0] == "setup" || args[0] == "uninstall") && args[1] == "--preview" {
		return syscall.Exec("/usr/bin/bash", append([]string{"bash", "/usr/local/lib/vps-monitor/install.sh", "--installed"}, args...), []string{"PATH=/usr/bin:/bin", "HOME=/root", "LANG=C"})
	}
	if len(args) != 2 || args[0] != "setup" {
		return usage
	}
	c, err := ingest.Load(configPath)
	if err != nil || !setup.ValidHost(c.Web.RPID) || c.Web.Origin != "https://"+c.Web.RPID {
		return errors.New("check dashboard configuration")
	}
	switch args[1] {
	case "verify":
		return setup.Verify(ctx, c.Web.RPID)
	case "cleanup":
		// The uninstall wizard passes the confirmed host and token over stdin.
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 4600))
		if err != nil {
			return errors.New("cannot read cleanup authorization")
		}
		confirmation, token, ok := strings.Cut(string(raw), "\n")
		if !ok || confirmation != "DELETE "+c.Web.RPID {
			return errors.New("missing Cloudflare cleanup confirmation")
		}
		return setup.Cleanup(ctx, c.Web.RPID, token, setupDir+"/state.json", out)
	case "publish":
		token, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
		if err != nil || len(token) > 4096 {
			return errors.New("invalid token input")
		}
		return setup.Publish(ctx, c.Web.RPID, strings.TrimSpace(string(token)), setupDir+"/state.json", connectTunnel, out)
	case "enroll":
		if info, e := os.Stdout.Stat(); e != nil || info.Mode()&os.ModeCharDevice == 0 {
			return errors.New("use a private terminal for enrollment")
		}
		return enroll(ctx, c.Web.Origin, os.Stdin, out, func(ctx context.Context, cmd auth.Command) (auth.Result, error) {
			return control(ctx, controlPath, cmd)
		})
	}
	return usage
}

func connectTunnel(ctx context.Context, token string) error {
	const unit = "vps-monitor-tunnel.service"
	const file = "/etc/systemd/system/" + unit
	const credential = setupDir + "/tunnel.token"
	run := func(args ...string) error {
		sub, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(sub, "/usr/bin/systemctl", args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		return cmd.Run()
	}
	current, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) || err == nil && !bytes.Equal(current, tunnelUnit) {
		return errors.New("existing connector unit conflict")
	}
	if os.IsNotExist(err) {
		if err := setup.Atomic(file, tunnelUnit, 0644); err != nil {
			return err
		}
	}
	old, readErr := os.ReadFile(credential)
	if readErr != nil && !os.IsNotExist(readErr) {
		return errors.New("cannot check connector credential")
	}
	changed := string(old) != token
	if changed {
		if err := setup.Atomic(credential, []byte(token), 0600); err != nil {
			return err
		}
	}
	check := exec.CommandContext(ctx, "/usr/bin/systemd-analyze", "verify", "--man=no", file)
	check.Env = []string{"PATH=/usr/bin:/bin"}
	if check.Run() != nil {
		return errors.New("dedicated connector unit failed verification")
	}
	if run("daemon-reload") != nil || run("enable", unit) != nil {
		return errors.New("cannot enable dedicated connector")
	}
	action := "start"
	if changed {
		action = "restart"
	}
	if run(action, unit) != nil {
		return errors.New("cannot start dedicated connector, check cloudflared and rerun setup")
	}
	return nil
}

type adminCall func(context.Context, auth.Command) (auth.Result, error)

var safeID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func enroll(ctx context.Context, origin string, in io.Reader, out io.Writer, call adminCall) error {
	result, err := call(ctx, auth.Command{Action: "list"})
	if err != nil {
		return errors.New("dashboard control unavailable, check the local service")
	}
	var pending []auth.Key
	for _, k := range result.Keys {
		if k.State == "approved" {
			fmt.Fprintln(out, "An approved passkey exists. Sign in at", origin+"/login/", "Use local recovery if access is lost.")
			return nil
		}
		if k.State == "pending" {
			pending = append(pending, k)
		}
	}
	if len(pending) == 0 {
		invite, err := call(ctx, auth.Command{Action: "invite"})
		if err != nil || !safeID.MatchString(invite.Invitation) {
			return errors.New("cannot issue invitation")
		}
		fmt.Fprintf(out, "Open %s/invitation/ and enter this single-use code within five minutes:\n%s\n", origin, invite.Invitation)
		wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for len(pending) == 0 {
			r, err := call(wait, auth.Command{Action: "pending"})
			if err != nil {
				return errors.New("cannot check pending passkeys, rerun setup")
			}
			pending = r.Keys
			if len(pending) > 0 {
				break
			}
			select {
			case <-wait.Done():
				return errors.New("invitation timed out, rerun setup")
			case <-tick.C:
			}
		}
	}
	for _, k := range pending {
		if k.State != "pending" || !safeID.MatchString(k.ID) {
			return errors.New("invalid pending credential")
		}
		fmt.Fprintln(out, "Pending ID:", k.ID)
	}
	fmt.Fprint(out, "Paste the full matching ID from your browser to approve it locally (Enter cancels): ")
	scanner := bufio.NewScanner(in)
	if scanner.Scan() {
		for _, k := range pending {
			if scanner.Text() != k.ID {
				continue
			}
			if _, err := call(ctx, auth.Command{Action: "approve", ID: k.ID}); err != nil {
				return errors.New("passkey approval failed")
			}
			fmt.Fprintln(out, "Approved. Verify sign-in at", origin+"/login/")
			return nil
		}
	}
	return errors.New("no matching credential selected, no passkey approved")
}
