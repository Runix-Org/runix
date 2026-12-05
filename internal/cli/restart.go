package cli

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"syscall"

	"runix/internal/preferences"
	"runix/internal/ui/product"
	"runix/internal/uiscale"
)

// restartPlan validates an explicit restart before the product's complete teardown.
// Exec keeps the PID and inherited stdio; the election lock is released by close-on-exec.
type restartPlan struct {
	command   *Command
	endpoint  string
	settings  preferences.Values
	path      string
	args      []string
	requested bool
}

func newRestartPlan(command *Command, endpoint string, settings preferences.Values) *restartPlan {
	return &restartPlan{command: command, endpoint: endpoint, settings: settings}
}

func (p *restartPlan) scaleOptions() product.ScaleOptions {
	options := product.ScaleOptions{
		Percent: 100, EffectivePercent: 100, Save: p.save,
		Restart: func() error { return p.prepare("appearance", "interface-scale") },
	}
	saved := false
	percent, found, err := uiscale.Load(p.settings)
	options.LoadError = err
	if err == nil && found {
		saved = true
		options.Percent = float64(percent)
		options.LoadError = os.Setenv("QT_SCALE_FACTOR", strconv.FormatFloat(float64(percent)/100, 'f', -1, 64))
	}
	// An inherited factor remains the running and next-start value until a scale is saved.
	if factor, err := strconv.ParseFloat(os.Getenv("QT_SCALE_FACTOR"), 64); err == nil &&
		factor > 0 && !math.IsInf(factor, 0) {
		options.EffectivePercent = factor * 100
		if !saved {
			options.Percent = options.EffectivePercent
		}
	}
	return options
}

func (p *restartPlan) save(percent int) error {
	if err := uiscale.Save(p.settings, percent); err != nil {
		return fmt.Errorf("save interface scale: %w", err)
	}
	return nil
}

func (p *restartPlan) prepare(section, anchor string) error {
	path, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate runix for restart: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("inspect runix for restart: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("runix is no longer executable at %s", path)
	}
	args := []string{path, "--activation-socket", p.endpoint}
	if p.command.DisableDesktopIntegration {
		args = append(args, "--disable-desktop-integration")
	}
	args = p.command.appendDebugRestartArgs(args)
	args = append(args, "cmd", "full", "--page", "settings")
	if section != "general" {
		args = append(args, "--section", section)
	}
	args = append(args, "--anchor", anchor)
	p.path, p.args, p.requested = path, args, true
	return nil
}

func (p *restartPlan) execute() error {
	// #nosec G204 -- Restart the current executable with explicit, parser-validated product options.
	if err := syscall.Exec(p.path, p.args, os.Environ()); err != nil {
		return fmt.Errorf("restart runix: %w; start runix again to use the saved settings", err)
	}
	return nil
}
