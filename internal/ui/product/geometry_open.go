package product

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"time"

	"runix/internal/usage"
)

// Static rules run during mapping, before Hyprland presents the opening animation.
// Qt's pre-map DPR may be rounded; application scale is independent of output scale.
func prepareGeometryForTitle(parent context.Context, request geometryRequest, saved *usage.WindowGeometry,
	scale float64, title string,
) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "hyprctl", "-j", "monitors").Output()
	if err != nil {
		return fmt.Errorf("read Hyprland monitors: %w", err)
	}
	var monitors []geometryMonitor
	if err = json.Unmarshal(output, &monitors); err != nil {
		return err
	}
	var current *geometryMonitor
	for i := range monitors {
		if monitors[i].Disabled || monitors[i].Scale <= 0 {
			continue
		}
		if current == nil || monitors[i].Focused {
			current = &monitors[i]
		}
	}
	if current == nil {
		return fmt.Errorf("the window has no available monitor")
	}
	target := restoredMonitor(saved, monitors, *current)
	if scale <= 0 {
		scale = 1
	}
	width := int(math.Round(float64(request.Width) * scale))
	height := int(math.Round(float64(request.Height) * scale))
	x, y, width, height := restoredBounds(saved, monitors, target, width, height)
	code := fmt.Sprintf(`hl.window_rule({name=%q,enabled=true,match={class="^runix$",title=%q},`+
		`float=true,monitor=%q,size={%d,%d},move={%d,%d}})`,
		geometryRuleName(title), "^"+title+"$", fmt.Sprint(target.ID), width, height, x-target.X, y-target.Y)
	return evaluateGeometry(ctx, code)
}

func geometryRuleName(title string) string {
	if title == "runix Settings" {
		return "runix-settings-placement"
	}
	return "runix-launcher-placement"
}

func disableGeometryRule(ctx context.Context, title string) error {
	return evaluateGeometry(ctx, fmt.Sprintf(`hl.window_rule({name=%q,enabled=false,`+
		`match={class="^runix$",title=%q}})`, geometryRuleName(title), "^"+title+"$"))
}

func restoredMonitor(saved *usage.WindowGeometry, monitors []geometryMonitor, current geometryMonitor) geometryMonitor {
	if saved != nil && saved.Positioned {
		for _, monitor := range monitors {
			if monitor.Disabled || monitor.Scale <= 0 {
				continue
			}
			left, top, right, bottom := monitor.bounds()
			if saved.X >= left && saved.X < right && saved.Y >= top && saved.Y < bottom {
				return monitor
			}
		}
	}
	return current
}
