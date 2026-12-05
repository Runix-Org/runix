package product

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"runix/internal/usage"
)

type geometryClient struct {
	Address          string `json:"address"`
	PID              int    `json:"pid"`
	Title            string `json:"title"`
	InitialTitle     string `json:"initialTitle"`
	Mapped           bool   `json:"mapped"`
	Floating         bool   `json:"floating"`
	Fullscreen       int    `json:"fullscreen"`
	FullscreenClient int    `json:"fullscreenClient"`
	At               [2]int `json:"at"`
	Size             [2]int `json:"size"`
	Monitor          int    `json:"monitor"`
}

type geometryMonitor struct {
	ID        int     `json:"id"`
	X         int     `json:"x"`
	Y         int     `json:"y"`
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Scale     float64 `json:"scale"`
	Transform int     `json:"transform"`
	Reserved  [4]int  `json:"reserved"`
	Disabled  bool    `json:"disabled"`
	Focused   bool    `json:"focused"`
}

func ownGeometryForTitle(parent context.Context, title string) (*geometryClient, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "hyprctl", "-j", "clients").Output()
	if err != nil {
		return nil, fmt.Errorf("read Hyprland windows: %w", err)
	}
	var clients []geometryClient
	if err = json.Unmarshal(output, &clients); err != nil {
		return nil, err
	}
	for i := range clients {
		client := &clients[i]
		if client.PID == os.Getpid() && client.Mapped && client.Address != "" &&
			client.Title == title && client.InitialTitle == title {
			return client, nil
		}
	}
	return nil, nil
}

func stableGeometryForTitle(ctx context.Context, title string, readQt func(context.Context) ([2]int, error)) (
	*geometryClient, [2]int, error,
) {
	var previousNative, previousQt [2]int
	prepared := false
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		client, err := ownGeometryForTitle(ctx, title)
		if err != nil {
			return nil, [2]int{}, err
		}
		if client != nil && client.Size[0] > 0 && client.Size[1] > 0 {
			if !prepared {
				// Normalize before measuring: fullscreen dimensions are not the floating Qt/compositor ratio.
				code := fmt.Sprintf(`local w=nil; for _,c in ipairs(hl.get_windows()) do `+
					`if c.pid==%d and c.address=="%s" and c.title=="%s" and c.initial_title=="%s" `+
					`and c.mapped then w=c; break end end; `+
					`if not w then error("runix window is not mapped") end; `+
					`hl.dispatch(hl.dsp.window.fullscreen_state(`+
					`{action="set",internal=0,client=0,layout_aware=false,window=w})); `+
					`hl.dispatch(hl.dsp.window.float({action="enable",window=w}))`,
					os.Getpid(), client.Address, title, title)
				if err := evaluateGeometry(ctx, code); err != nil {
					return nil, [2]int{}, err
				}
				prepared = true
				continue
			}
		}
		if client != nil && client.Floating && client.Fullscreen == 0 && client.FullscreenClient == 0 &&
			client.Size[0] > 0 && client.Size[1] > 0 {
			qtSize, sizeErr := readQt(ctx)
			if sizeErr != nil {
				return nil, [2]int{}, sizeErr
			}
			if client.Size == previousNative && qtSize == previousQt {
				return client, qtSize, nil
			}
			previousNative, previousQt = client.Size, qtSize
		}
		select {
		case <-ctx.Done():
			return nil, [2]int{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func placeGeometry(parent context.Context, request geometryRequest, saved *usage.WindowGeometry,
	readQt func(context.Context) ([2]int, error),
) error {
	return placeGeometryForTitle(parent, request, saved, readQt, "runix")
}

func placeGeometryForTitle(parent context.Context, request geometryRequest, saved *usage.WindowGeometry,
	readQt func(context.Context) ([2]int, error), title string,
) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	client, qtSize, err := stableGeometryForTitle(ctx, title, readQt)
	if err != nil {
		return err
	}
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
		if monitors[i].ID == client.Monitor && !monitors[i].Disabled && monitors[i].Scale > 0 {
			current = &monitors[i]
			break
		}
	}
	if current == nil {
		return fmt.Errorf("the window has no available monitor")
	}
	scale := float64(client.Size[0]) / float64(qtSize[0])
	width := int(math.Round(float64(request.Width) * scale))
	height := int(math.Round(float64(request.Height) * scale))
	x, y, width, height := restoredBounds(saved, monitors, *current, width, height)
	if client.At == [2]int{x, y} && client.Size == [2]int{width, height} {
		return nil
	}
	code := fmt.Sprintf(`local w=nil; for _,c in ipairs(hl.get_windows()) do `+
		`if c.pid==%d and c.address=="%s" and c.title=="%s" and c.initial_title=="%s" `+
		`and c.mapped then w=c; break end end; `+
		`if not w then error("runix window is not mapped") end; `+
		`hl.dispatch(hl.dsp.window.resize({x=%d,y=%d,relative=false,window=w})); `+
		`hl.dispatch(hl.dsp.window.move({x=%d,y=%d,relative=false,window=w}))`,
		os.Getpid(), client.Address, title, title, width, height, x, y)
	return evaluateGeometry(ctx, code)
}

func evaluateGeometry(ctx context.Context, code string) error {
	output, err := exec.CommandContext(ctx, "hyprctl", "eval", code).CombinedOutput()
	if err != nil {
		return fmt.Errorf("set Hyprland geometry: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if strings.TrimSpace(string(output)) != "ok" {
		return fmt.Errorf("set Hyprland geometry: %s", output)
	}
	return nil
}

// A missing output or off-screen saved position falls back to the current output.
// Clamp against its usable area, including rotated outputs and reserved panels.
func restoredBounds(saved *usage.WindowGeometry, monitors []geometryMonitor,
	current geometryMonitor, width, height int,
) (int, int, int, int) {
	target := restoredMonitor(saved, monitors, current)
	positioned := false
	if saved != nil && saved.Positioned {
		left, top, right, bottom := target.bounds()
		positioned = saved.X >= left && saved.X < right && saved.Y >= top && saved.Y < bottom
	}
	left, top, right, bottom := target.bounds()
	width, height = max(1, min(width, right-left)), max(1, min(height, bottom-top))
	x, y := left+(right-left-width)/2, top+(bottom-top-height)/2
	if positioned {
		x, y = saved.X, saved.Y
	}
	return max(left, min(x, right-width)), max(top, min(y, bottom-height)), width, height
}

func (m geometryMonitor) bounds() (int, int, int, int) {
	width, height := m.Width, m.Height
	if m.Transform%2 != 0 {
		width, height = height, width
	}
	width = int(math.Round(float64(width) / m.Scale))
	height = int(math.Round(float64(height) / m.Scale))
	return m.X + m.Reserved[0], m.Y + m.Reserved[1],
		m.X + width - m.Reserved[2], m.Y + height - m.Reserved[3]
}
