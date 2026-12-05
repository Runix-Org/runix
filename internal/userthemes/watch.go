package userthemes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const debounceDelay = 80 * time.Millisecond

// Watcher serializes scans and publishes complete replacement snapshots.
type Watcher struct {
	root    string
	publish func(Snapshot)
	refresh chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
}

// Watch starts a recursive watcher. The initial snapshot is published asynchronously.
func Watch(root string, publish func(Snapshot)) *Watcher {
	ctx, cancel := context.WithCancel(context.Background())
	watcher := &Watcher{
		root: root, publish: publish, refresh: make(chan struct{}, 1),
		cancel: cancel, done: make(chan struct{}),
	}
	go func() {
		defer cancel()
		watcher.run(ctx)
	}()
	watcher.Refresh()
	return watcher
}

// Refresh requests a scan; bursts are coalesced.
func (watcher *Watcher) Refresh() {
	select {
	case watcher.refresh <- struct{}{}:
	default:
	}
}

// Close stops the watcher and waits for its worker to exit.
func (watcher *Watcher) Close() {
	watcher.once.Do(watcher.cancel)
	<-watcher.done
}

func (watcher *Watcher) run(ctx context.Context) {
	defer close(watcher.done)
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		watcher.publishSnapshot(withProblem(Load(watcher.root), ".", err))
		return
	}
	defer fsw.Close()
	watched := make(map[string]struct{})
	var timer *time.Timer
	var timerC <-chan time.Time
	watcher.scan(fsw, watched)
	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-watcher.refresh:
			resetTimer(&timer, &timerC)
		case <-timerC:
			timerC = nil
			watcher.scan(fsw, watched)
		case event, ok := <-fsw.Events:
			if !ok {
				return
			}
			if event.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				if _, ok := watched[event.Name]; ok {
					for dir := range watched {
						if dir == event.Name || strings.HasPrefix(dir, event.Name+string(os.PathSeparator)) {
							_ = fsw.Remove(dir)
							delete(watched, dir)
						}
					}
				}
			}
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename|fsnotify.Chmod) != 0 {
				resetTimer(&timer, &timerC)
			}
		case watchErr, ok := <-fsw.Errors:
			if !ok {
				return
			}
			if errors.Is(watchErr, fsnotify.ErrEventOverflow) {
				for dir := range watched {
					_ = fsw.Remove(dir)
					delete(watched, dir)
				}
				resetTimer(&timer, &timerC)
				continue
			}
			watcher.publishSnapshot(withProblem(Load(watcher.root), ".", watchErr))
			resetTimer(&timer, &timerC)
		}
	}
}

func (watcher *Watcher) scan(fsw *fsnotify.Watcher, watched map[string]struct{}) {
	watchErr := watcher.reconcile(fsw, watched)
	snapshot := Load(watcher.root)
	if watchErr != nil {
		snapshot = withProblem(snapshot, ".", watchErr)
	}
	watcher.publishSnapshot(snapshot)
}

func resetTimer(timer **time.Timer, timerC *<-chan time.Time) {
	if *timer == nil {
		*timer = time.NewTimer(debounceDelay)
	} else {
		if !(*timer).Stop() {
			select {
			case <-(*timer).C:
			default:
			}
		}
		(*timer).Reset(debounceDelay)
	}
	*timerC = (*timer).C
}

func (watcher *Watcher) reconcile(fsw *fsnotify.Watcher, watched map[string]struct{}) error {
	want := make(map[string]struct{})
	root, err := filepath.Abs(watcher.root)
	if err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
		var walk func(string) error
		walk = func(dir string) error {
			want[dir] = struct{}{}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				return readErr
			}
			for _, entry := range entries {
				if !entry.IsDir() {
					continue
				}
				child := filepath.Join(dir, entry.Name())
				childInfo, statErr := os.Lstat(child)
				if statErr != nil {
					if errors.Is(statErr, os.ErrNotExist) {
						continue
					}
					return statErr
				}
				if childInfo.Mode()&os.ModeSymlink == 0 && childInfo.IsDir() {
					if walkErr := walk(child); walkErr != nil {
						return walkErr
					}
				}
			}
			return nil
		}
		if err := walk(root); err != nil {
			return err
		}
	} else {
		parent := filepath.Dir(root)
		for {
			parentInfo, statErr := os.Lstat(parent)
			if statErr == nil && parentInfo.IsDir() && parentInfo.Mode()&os.ModeSymlink == 0 {
				want[parent] = struct{}{}
				break
			}
			if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
				return statErr
			}
			next := filepath.Dir(parent)
			if next == parent {
				return errors.New("no existing directory ancestor for theme root")
			}
			parent = next
		}
	}
	parent := filepath.Dir(root)
	if parentInfo, parentErr := os.Lstat(parent); parentErr == nil && parentInfo.IsDir() &&
		parentInfo.Mode()&os.ModeSymlink == 0 {
		want[parent] = struct{}{}
	} else if parentErr != nil && !errors.Is(parentErr, os.ErrNotExist) {
		return parentErr
	}
	for dir := range watched {
		if _, ok := want[dir]; !ok {
			_ = fsw.Remove(dir)
			delete(watched, dir)
		}
	}
	for dir := range want {
		if _, ok := watched[dir]; ok {
			continue
		}
		if err := fsw.Add(dir); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return err
		}
		watched[dir] = struct{}{}
	}
	return nil
}

func (watcher *Watcher) publishSnapshot(snapshot Snapshot) {
	if watcher.publish != nil {
		watcher.publish(snapshot)
	}
}

func withProblem(snapshot Snapshot, path string, err error) Snapshot {
	snapshot.Problems = append(snapshot.Problems, Problem{Path: path, Err: err})
	return snapshot
}
