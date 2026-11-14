package desktop

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Browser is a current desktop-ID choice, not a saved preference. Private means
// a declared URL-capable new-private-window action, not verified browser privacy.
type Browser struct {
	ID      string
	Name    string
	Icon    string
	HTTP    bool
	HTTPS   bool
	Private bool
}

// BrowserSnapshot is an independent view of one effective desktop generation.
type BrowserSnapshot struct {
	Generation uint64
	Choices    []Browser
}

// URLRequest captures caller choices. Generation must match the current browser
// snapshot; the caller separately validates its shortcut's source generation.
type URLRequest struct {
	URL              string
	BrowserID        string
	DefaultBrowserID string
	Private          bool
	Generation       uint64
}

// URLResult reports the captured browser and nonfatal system-association errors.
// An error from Open must never cause an automatic retry: handoff may have occurred.
type URLResult struct {
	BrowserID   string
	Diagnostics []string
}

// Browsers consumes the existing live desktop snapshots. It never scans a second
// tree or writes preferences. Call Update on the catalog worker and Open off the UI thread.
type Browsers struct {
	mu          sync.Mutex
	current     *Snapshot
	choices     []Browser
	launcher    *Launcher
	environment []string
	path        string
	ctx         context.Context
	cancel      context.CancelFunc
	work        sync.WaitGroup
	closed      bool
	closeOnce   sync.Once
}

func NewBrowsers(environment []string) *Browsers {
	return newBrowsers(environment, NewLauncher(environment))
}

func newBrowsers(environment []string, launcher *Launcher) *Browsers {
	ctx, cancel := context.WithCancel(context.Background())
	b := &Browsers{launcher: launcher, environment: slices.Clone(environment), ctx: ctx, cancel: cancel}
	for _, variable := range environment {
		if value, found := strings.CutPrefix(variable, "PATH="); found {
			b.path = value
		}
	}
	return b
}

// Update publishes current choices from the same effective sources as application
// launch. Older completed work cannot overwrite a newer generation.
func (b *Browsers) Update(snapshot *Snapshot) {
	if snapshot == nil {
		return
	}
	choices := make([]Browser, 0)
	for _, record := range snapshot.visible {
		entry := record.Entry
		http := slices.Contains(entry.MimeTypes, "x-scheme-handler/http")
		https := slices.Contains(entry.MimeTypes, "x-scheme-handler/https")
		if (!http && !https) || !b.usable(entry, false) {
			continue
		}
		_, private := b.privateExec(entry)
		choices = append(choices, Browser{
			ID: record.Source.ID, Name: fallback(entry.Name.Selected, entry.Name.Base),
			Icon: fallback(entry.Icon.Selected, entry.Icon.Base), HTTP: http, HTTPS: https, Private: private,
		})
	}
	slices.SortFunc(choices, func(a, c Browser) int { return strings.Compare(a.ID, c.ID) })
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || (b.current != nil && b.current.Generation() > snapshot.Generation()) {
		return
	}
	b.current, b.choices = snapshot, choices
}

func (b *Browsers) Snapshot() BrowserSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := BrowserSnapshot{Choices: slices.Clone(b.choices)}
	if b.current != nil {
		result.Generation = b.current.Generation()
	}
	return result
}

func (b *Browsers) usable(entry Entry, private bool) bool {
	if entry.DBusActivatable && !private {
		_, _, err := applicationBusTarget(entry.Source.ID)
		return err == nil
	}
	argv, err := CompileURLExec(entry, "https://runix.invalid/")
	if err != nil {
		return false
	}
	if _, err = resolveExecutable(argv[0], b.path); err != nil {
		return false
	}
	if entry.Terminal {
		_, err = resolveExecutable("xdg-terminal-exec", b.path)
	}
	return err == nil
}

func (b *Browsers) privateExec(entry Entry) (ExecValue, bool) {
	for _, action := range entry.Actions {
		if action.ID != "new-private-window" {
			continue
		}
		entry.Exec = action.Exec
		return action.Exec, b.usable(entry, true)
	}
	return ExecValue{}, false
}

// Open chooses before handoff. Missing/unusable candidates can fall through;
// once a route is captured and submitted, even a start error ends this request.
func (b *Browsers) Open(ctx context.Context, request URLRequest) (URLResult, error) {
	parsed, err := url.Parse(request.URL)
	if err != nil || parsed == nil || parsed.Hostname() == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.IndexFunc(request.URL, unicode.IsControl) >= 0 {
		return URLResult{}, fmt.Errorf("use an absolute HTTP or HTTPS URL with a host and no control characters")
	}
	b.mu.Lock()
	if b.closed || b.current == nil || b.current.Generation() != request.Generation {
		b.mu.Unlock()
		return URLResult{}, fmt.Errorf("browser selection is stale; refresh browser choices and try again")
	}
	snapshot := b.current
	choices := slices.Clone(b.choices)
	b.work.Add(1)
	b.mu.Unlock()
	defer b.work.Done()
	ctx, cancel := context.WithTimeout(ctx, HandoffTimeout)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	result, selected, privateExec, chosen := b.resolveChoice(ctx, request, parsed, snapshot, choices)
	// Association lookup and preflight may take time. Validate again atomically
	// with capture; later publications cannot redirect the accepted route.
	b.mu.Lock()
	current := !b.closed && b.current != nil && b.current.Generation() == request.Generation
	b.mu.Unlock()
	if !current {
		return result, fmt.Errorf("browser selection changed; refresh browser choices and try again")
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if !chosen {
		if request.Private {
			return result, fmt.Errorf("no browser supports a URL-capable new-private-window action; " +
				"choose another browser or turn off Private")
		}
		return result, fmt.Errorf("no available browser can open this URL scheme; " +
			"install a browser with HTTP or HTTPS support")
	}
	if request.Private {
		err = b.launcher.OpenPrivateURL(ctx, selected, privateExec, request.URL)
	} else {
		err = b.launcher.OpenURL(ctx, selected, request.URL)
	}
	return result, err
}

// Preview resolves the browser Open would use for a URL without handing it off.
// It may query xdg-mime, so callers must run it outside the UI thread.
func (b *Browsers) Preview(ctx context.Context, request URLRequest) (URLResult, error) {
	parsed, err := url.Parse(request.URL)
	if err != nil || parsed == nil || parsed.Hostname() == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		strings.IndexFunc(request.URL, unicode.IsControl) >= 0 {
		return URLResult{}, fmt.Errorf("use an absolute HTTP or HTTPS URL with a host and no control characters")
	}
	b.mu.Lock()
	if b.closed || b.current == nil || b.current.Generation() != request.Generation {
		b.mu.Unlock()
		return URLResult{}, fmt.Errorf("browser selection is stale; refresh browser choices and try again")
	}
	snapshot := b.current
	choices := slices.Clone(b.choices)
	b.work.Add(1)
	b.mu.Unlock()
	defer b.work.Done()
	ctx, cancel := context.WithTimeout(ctx, HandoffTimeout)
	defer cancel()
	stop := context.AfterFunc(b.ctx, cancel)
	defer stop()
	result, _, _, chosen := b.resolveChoice(ctx, request, parsed, snapshot, choices)
	b.mu.Lock()
	current := !b.closed && b.current != nil && b.current.Generation() == request.Generation
	b.mu.Unlock()
	if !current {
		return result, fmt.Errorf("browser selection changed; refresh browser choices and try again")
	}
	if err = ctx.Err(); err != nil {
		return result, err
	}
	if !chosen {
		if request.Private {
			return result, fmt.Errorf("no browser supports a URL-capable new-private-window action; " +
				"choose another browser or turn off Private")
		}
		return result, fmt.Errorf("no available browser can open this URL scheme; " +
			"install a browser with HTTP or HTTPS support")
	}
	return result, nil
}

func (b *Browsers) resolveChoice(ctx context.Context, request URLRequest, parsed *url.URL,
	snapshot *Snapshot, choices []Browser,
) (URLResult, Entry, ExecValue, bool) {
	var result URLResult
	var selected Entry
	var privateExec ExecValue
	seen := make(map[string]bool, len(choices))
	choose := func(id string) bool {
		if id == "" || seen[id] {
			return false
		}
		seen[id] = true
		record, exists := snapshot.records[id]
		if !exists || !record.Valid || !record.Visible ||
			!slices.Contains(record.Entry.MimeTypes, "x-scheme-handler/"+parsed.Scheme) ||
			!b.usable(record.Entry, false) {
			return false
		}
		if request.Private {
			var capable bool
			privateExec, capable = b.privateExec(record.Entry)
			if !capable {
				return false
			}
		}
		selected = record.Entry
		result.BrowserID = id
		return true
	}
	chosen := choose(request.BrowserID) || choose(request.DefaultBrowserID)
	if !chosen {
		id, lookupErr := b.systemDefault(ctx, parsed.Scheme)
		if lookupErr != nil {
			result.Diagnostics = append(result.Diagnostics, lookupErr.Error())
		}
		chosen = choose(id)
	}
	if !chosen {
		for _, browser := range choices {
			if choose(browser.ID) {
				chosen = true
				break
			}
		}
	}
	return result, selected, privateExec, chosen
}

// systemDefault has a separate short bound so a hung optional lookup does not
// consume the entire handoff deadline and prevent remaining-browser fallback.
func (b *Browsers) systemDefault(ctx context.Context, scheme string) (string, error) {
	program, err := resolveExecutable("xdg-mime", b.path)
	if err != nil {
		return "", fmt.Errorf("cannot read the system browser; install xdg-utils and add xdg-mime to PATH: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, program, "query", "default", "x-scheme-handler/"+scheme)
	command.Env = b.environment
	command.WaitDelay = 100 * time.Millisecond
	output := &associationOutput{}
	command.Stdout = output
	if err = command.Run(); err != nil {
		return "", fmt.Errorf("cannot read the system browser for %s: %w", scheme, err)
	}
	id := strings.TrimSpace(string(output.data))
	if id == "" || !strings.HasSuffix(id, ".desktop") || strings.ContainsAny(id, "/\\\r\n\x00") {
		return "", fmt.Errorf("system browser lookup for %s did not return one desktop ID", scheme)
	}
	return id, nil
}

// associationOutput bounds output without unbounded capture or a pipe that can
// block forever when an external helper misbehaves.
type associationOutput struct{ data []byte }

func (o *associationOutput) Write(data []byte) (int, error) {
	if len(o.data)+len(data) > 4096 {
		return 0, fmt.Errorf("system browser desktop ID exceeds the output limit")
	}
	o.data = append(o.data, data...)
	return len(data), nil
}

func (b *Browsers) Close() {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		b.cancel()
		b.mu.Unlock()
		b.work.Wait()
		b.launcher.Close()
	})
}
