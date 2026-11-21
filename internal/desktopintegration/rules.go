package desktopintegration

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// StartWindowRules installs the product's rules before its first window is mapped.
// The event subscription is opened first so a concurrent reload cannot be missed.
// Disabled mode does not inspect the environment or contact the compositor.
func StartWindowRules(parent context.Context, enabled bool, report func(error)) (func(), error) {
	if !enabled {
		return func() {}, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	signature := os.Getenv("HYPRLAND_INSTANCE_SIGNATURE")
	if !filepath.IsAbs(runtimeDir) || signature == "" || filepath.Base(signature) != signature {
		return nil, fmt.Errorf("window rules need XDG_RUNTIME_DIR and HYPRLAND_INSTANCE_SIGNATURE")
	}
	path := filepath.Join(runtimeDir, "hypr", signature, ".socket2.sock")
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("watch Hyprland configuration: %w", err)
	}
	return watchWindowRules(parent, conn, setWindowRules, report)
}

func watchWindowRules(parent context.Context, conn net.Conn,
	apply func(context.Context, bool) error, report func(error),
) (func(), error) {
	ctx, cancel := context.WithCancel(parent)
	closeOnCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	set := func(enabled bool) error {
		bounded, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		return apply(bounded, enabled)
	}
	if err := set(true); err != nil {
		cancel()
		closeOnCancel()
		_ = conn.Close()
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(conn)
		for scanner.Scan() {
			if scanner.Text() != "configreloaded>>" {
				continue
			}
			if err := set(true); err != nil && ctx.Err() == nil {
				report(err)
			}
		}
		if ctx.Err() == nil {
			err := scanner.Err()
			if err == nil {
				err = fmt.Errorf("the event connection closed")
			}
			report(fmt.Errorf("watch Hyprland configuration: %w; restart runix to restore window rules", err))
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			closeOnCancel()
			_ = conn.Close()
			<-done
			// Shutdown must not leave an enabled product-owned rule in the session.
			bounded, stop := context.WithTimeout(context.Background(), 2*time.Second)
			defer stop()
			if err := apply(bounded, false); err != nil {
				report(err)
			}
		})
	}, nil
}

func setWindowRules(ctx context.Context, enabled bool) error {
	// Exact titles keep launcher sizing behavior off the independently resizable settings host.
	code := fmt.Sprintf(`hl.window_rule({name="runix-launcher-window",enabled=%t,`+
		`match={class="^runix$",title="^runix$"},float=true,`+
		`suppress_event="fullscreen maximize"}); `+
		`hl.window_rule({name="runix-settings-window",enabled=%t,`+
		`match={class="^runix$",title="^runix Settings$"},float=true,`+
		`suppress_event="fullscreen maximize"})`, enabled, enabled)
	output, err := exec.CommandContext(ctx, "hyprctl", "eval", code).CombinedOutput()
	if err != nil {
		return fmt.Errorf("apply Hyprland window rules: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if strings.TrimSpace(string(output)) != "ok" {
		return fmt.Errorf("apply Hyprland window rules: %s", strings.TrimSpace(string(output)))
	}
	return nil
}
