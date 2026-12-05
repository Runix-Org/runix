package markdown

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/qml"
	semantic "runix/internal/markdown"
	"runix/internal/media"
	"runix/internal/ui/imageio"
)

const (
	attachmentQueueSize  = 32
	attachmentResultSize = 32
	maxPreviewViews      = 16
	maxPreviewResources  = 256
)

type attachmentResolver func(context.Context, string, string) ([]byte, func(), error)

type attachmentJob struct {
	id         string
	ctx        context.Context
	key        string
	view       string
	generation uint64
	owner      string
	uri        string
	maxWidth   int
}

type attachmentResult struct {
	id            string
	key           string
	view          string
	generation    uint64
	owner         string
	uri           string
	naturalWidth  int
	naturalHeight int
	image         *qt.QImage
	err           error
}

type previewView struct {
	generation uint64
	owner      string
	text       string
	ctx        context.Context
	cancel     context.CancelFunc
}

type attachmentManager struct {
	engine         *qml.QQmlApplicationEngine
	resolver       attachmentResolver
	ctx            context.Context
	cancel         context.CancelFunc
	jobs           chan attachmentJob
	results        chan attachmentResult
	workers        sync.WaitGroup
	timer          *qt.QTimer
	views          map[string]previewView
	loaded         map[string]bool
	loadedSizes    map[string]int64
	failed         map[string]bool
	inflight       map[string]string
	pending        map[string]string
	requestKeys    map[string]string
	cancels        map[string]context.CancelFunc
	reservations   map[string]int64
	jobViews       map[string]string
	loadedBytes    int64
	reservedBytes  int64
	owners         map[string]bool
	notify         func()
	nextJob        uint64
	nextGeneration uint64
	stopped        bool
}

var attachmentManagers sync.Map // map[uintptr]*attachmentManager; removed on stop or engine destruction.

func engineKey(engine *qml.QQmlApplicationEngine) uintptr {
	if engine == nil {
		return 0
	}
	return uintptr(engine.QQmlEngine.UnsafePointer())
}

func managerFor(engine *qml.QQmlApplicationEngine) *attachmentManager {
	value, ok := attachmentManagers.Load(engineKey(engine))
	if !ok {
		return nil
	}
	manager, ok := value.(*attachmentManager)
	if !ok {
		return nil
	}
	return manager
}

func installAttachmentManager(engine *qml.QQmlApplicationEngine, notify func()) {
	ctx, cancel := context.WithCancel(context.Background())
	manager := &attachmentManager{
		engine: engine, ctx: ctx, cancel: cancel,
		jobs: make(chan attachmentJob, attachmentQueueSize), results: make(chan attachmentResult, attachmentResultSize),
		views: make(map[string]previewView), loaded: make(map[string]bool), loadedSizes: make(map[string]int64),
		failed: make(map[string]bool), inflight: make(map[string]string),
		pending: make(map[string]string), requestKeys: make(map[string]string),
		cancels: make(map[string]context.CancelFunc), reservations: make(map[string]int64),
		jobViews: make(map[string]string), owners: make(map[string]bool), notify: notify,
	}
	key := engineKey(engine)
	attachmentManagers.Store(key, manager)
	engine.OnDestroyed(func() { manager.engineDestroyed(key) })
}

// StopAttachmentResolver cancels and joins resolver work. Call on the GUI thread before engine teardown.
func StopAttachmentResolver(engine *qml.QQmlApplicationEngine) {
	key := engineKey(engine)
	manager := managerFor(engine)
	if manager == nil {
		return
	}
	if manager.timer != nil {
		manager.timer.Stop()
		manager.timer = nil
	}
	manager.stopWorkersAndDrain()
	for owner := range manager.owners {
		ClearAttachments(engine, owner)
	}
	manager.engine = nil
	attachmentManagers.CompareAndDelete(key, manager)
}

func (manager *attachmentManager) engineDestroyed(key uintptr) {
	manager.stopWorkersAndDrain()
	manager.timer = nil
	manager.engine = nil
	attachmentManagers.CompareAndDelete(key, manager)
}

func (manager *attachmentManager) stopWorkersAndDrain() {
	manager.stopped = true
	manager.cancel()
	for _, view := range manager.views {
		if view.cancel != nil {
			view.cancel()
		}
	}
	for _, cancel := range manager.cancels {
		cancel()
	}
	manager.workers.Wait()
	for {
		select {
		case result := <-manager.results:
			if result.image != nil {
				result.image.Delete()
			}
		default:
			return
		}
	}
}

// SetAttachmentResolver installs the Notes-side authorized read callback. Call on the GUI thread.
func SetAttachmentResolver(engine *qml.QQmlApplicationEngine,
	resolver func(context.Context, string, string) ([]byte, func(), error),
) error {
	manager := managerFor(engine)
	if manager == nil || resolver == nil || manager.stopped {
		return fmt.Errorf("attachment resolver for Markdown is unavailable")
	}
	if manager.resolver != nil {
		return fmt.Errorf("attachment resolver for Markdown is already installed")
	}
	manager.resolver = resolver
	for range 2 {
		manager.workers.Add(1)
		go manager.worker()
	}
	manager.timer = qt.NewQTimer2(engine.QObject)
	runtime.SetFinalizer(manager.timer, nil)
	manager.timer.OnTimeout(func() { manager.drain() })
	manager.timer.Start(25)
	return nil
}

func (manager *attachmentManager) worker() {
	defer manager.workers.Done()
	for {
		select {
		case <-manager.ctx.Done():
			return
		case job := <-manager.jobs:
			result := attachmentResult{
				id: job.id, key: job.key, view: job.view, generation: job.generation,
				owner: job.owner, uri: job.uri,
			}
			if job.ctx.Err() != nil {
				result.err = job.ctx.Err()
				manager.postResult(result)
				continue
			}
			encoded, release, err := manager.resolver(job.ctx, job.owner, job.uri)
			result.err = err
			if err == nil && job.ctx.Err() == nil {
				result.image, result.naturalWidth, result.naturalHeight, result.err = imageio.DecodePreview(
					job.ctx, encoded, job.maxWidth,
				)
			}
			if release != nil {
				release()
			}
			manager.postResult(result)
		}
	}
}

func (manager *attachmentManager) postResult(result attachmentResult) {
	select {
	case manager.results <- result:
	case <-manager.ctx.Done():
		if result.image != nil {
			result.image.Delete()
		}
	}
}

func (manager *attachmentManager) update(view, owner, text string, visible bool) {
	if manager == nil || manager.stopped || manager.resolver == nil || view == "" {
		return
	}
	previous, exists := manager.views[view]
	if !visible {
		if exists {
			manager.cancelView(view)
			delete(manager.views, view)
			if !manager.ownerVisible(previous.owner) {
				ClearAttachments(manager.engine, previous.owner)
			}
		}
		return
	}
	if exists && previous.owner == owner && previous.text == text {
		return
	}
	if exists {
		manager.cancelView(view)
		if previous.owner != owner {
			delete(manager.views, view)
			if !manager.ownerVisible(previous.owner) {
				ClearAttachments(manager.engine, previous.owner)
			}
		}
	} else if len(manager.views) >= maxPreviewViews {
		return
	}
	manager.nextGeneration++
	ctx, cancel := context.WithCancel(manager.ctx)
	manager.views[view] = previewView{
		generation: manager.nextGeneration, owner: owner, text: text, ctx: ctx, cancel: cancel,
	}
}

func (manager *attachmentManager) ownerVisible(owner string) bool {
	for _, state := range manager.views {
		if state.owner == owner {
			return true
		}
	}
	return false
}

func (manager *attachmentManager) clearOwnerState(owner string) {
	prefix := owner + "\x00"
	for key, size := range manager.loadedSizes {
		if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
			manager.loadedBytes -= size
			delete(manager.loadedSizes, key)
			delete(manager.loaded, key)
		}
	}
	for key := range manager.failed {
		if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
			delete(manager.failed, key)
		}
	}
	delete(manager.owners, owner)
}

func (manager *attachmentManager) cancelView(view string) {
	if state, ok := manager.views[view]; ok && state.cancel != nil {
		state.cancel()
	}
	prefix := view + "\x00"
	for id, cancel := range manager.cancels {
		if len(id) >= len(prefix) && id[:len(prefix)] == prefix {
			cancel()
			delete(manager.cancels, id)
			delete(manager.inflight, id)
			delete(manager.jobViews, id)
			if key := manager.requestKeys[id]; key != "" {
				delete(manager.pending, key)
				delete(manager.requestKeys, id)
			}
		}
	}
}

func (manager *attachmentManager) schedule(view, owner, uri string, maxWidth int) {
	if manager == nil || manager.stopped || manager.resolver == nil ||
		!semantic.AttachmentURI(uri) || maxWidth <= 0 {
		return
	}
	state, ok := manager.views[view]
	if !ok || state.owner != owner {
		return
	}
	key := owner + "\x00" + uri
	requestKey := fmt.Sprintf("%s\x00%s\x00%d", view, uri, state.generation)
	if _, ok := manager.pending[requestKey]; ok {
		return
	}
	if manager.loaded[key] || manager.failed[key] || len(manager.loaded)+len(manager.failed) >= maxPreviewResources {
		return
	}
	const reservation = media.MaxCacheBytes / 2
	if registeredResourceBytes(manager.engine)+manager.reservedBytes+reservation > media.MaxCacheBytes {
		return
	}
	manager.nextJob++
	id := fmt.Sprintf("%s\x00%s\x00%d", view, uri, manager.nextJob)
	ctx, cancel := context.WithCancel(state.ctx)
	job := attachmentJob{
		id: id, ctx: ctx, key: key, view: view, generation: state.generation,
		owner: owner, uri: uri, maxWidth: min(maxWidth, 32768),
	}
	select {
	case manager.jobs <- job:
		manager.inflight[id] = key
		manager.pending[requestKey] = id
		manager.requestKeys[id] = requestKey
		manager.cancels[id] = cancel
		manager.jobViews[id] = view
		manager.reservations[id] = reservation
		manager.reservedBytes += reservation
	default:
		cancel()
	}
}

func (manager *attachmentManager) drain() {
	if manager.stopped {
		return
	}
	changed := false
	defer func() {
		if changed && manager.notify != nil {
			manager.notify()
		}
	}()
	for {
		select {
		case result := <-manager.results:
			changed = true
			delete(manager.inflight, result.id)
			delete(manager.jobViews, result.id)
			if requestKey := manager.requestKeys[result.id]; requestKey != "" {
				delete(manager.pending, requestKey)
				delete(manager.requestKeys, result.id)
			}
			if reservation := manager.reservations[result.id]; reservation > 0 {
				manager.reservedBytes -= reservation
				delete(manager.reservations, result.id)
			}
			if cancel := manager.cancels[result.id]; cancel != nil {
				cancel()
				delete(manager.cancels, result.id)
			}
			state, ok := manager.views[result.view]
			if !ok || state.generation != result.generation || state.owner != result.owner {
				if result.image != nil {
					result.image.Delete()
				}
				continue
			}
			if result.err != nil || result.image == nil {
				if len(manager.loaded)+len(manager.failed) < maxPreviewResources {
					manager.failed[result.key] = true
				}
				if result.image != nil {
					result.image.Delete()
				}
				continue
			}
			bytes := result.image.SizeInBytes()
			if bytes <= 0 || bytes > media.MaxCacheBytes/2 ||
				bytes > media.MaxCacheBytes-registeredResourceBytes(manager.engine)-manager.reservedBytes {
				result.image.Delete()
				manager.failed[result.key] = true
				continue
			}
			if err := registerAttachment(manager.engine, result.owner, result.uri, result.image,
				result.naturalWidth, result.naturalHeight); err == nil {
				manager.loaded[result.key] = true
				manager.loadedSizes[result.key] = bytes
				manager.loadedBytes += bytes
				manager.owners[result.owner] = true
			} else {
				manager.failed[result.key] = true
			}
			result.image.Delete()
		default:
			return
		}
	}
}
