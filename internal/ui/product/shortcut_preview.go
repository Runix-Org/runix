package product

import (
	"context"

	"runix/internal/hotkeysettings"
)

// Only the latest unsent preview intent matters. This mailbox never blocks GUI input;
// replacing a queued preview is safe because each request owns a cancelled context.
func (a *shortcutAdapter) queuePreview(request shortcutCommand) {
	a.queuedPreview, a.previewQueued = request, true
	a.flushPreview()
}

func (a *shortcutAdapter) flushPreview() {
	if !a.previewQueued || a.stopped {
		return
	}
	select {
	case a.commands <- a.queuedPreview:
		a.queuedPreview, a.previewQueued = shortcutCommand{}, false
	default:
	}
}

func (a *shortcutAdapter) discardPreview() {
	if a.previewCancel != nil {
		a.previewCancel()
		a.previewCancel = nil
	}
	token := a.previewToken
	a.previewToken = 0
	a.previewPending, a.previewReady = false, false
	if a.stopped {
		a.queuedPreview, a.previewQueued = shortcutCommand{}, false
		return
	}
	if token != 0 {
		a.queuePreview(shortcutCommand{command: hotkeysettings.UICommand{
			Action: "discard-preview", Target: a.recordTarget, PreviewToken: token,
		}, ctx: a.lifetimeContext, sourceGeneration: a.recordSourceGeneration})
	}
}

func (a *shortcutAdapter) previewCandidate() {
	if !a.recording || a.busy || a.value.Capabilities.Ownership == hotkeysettings.SystemManaged ||
		!a.captureActive || !a.draft.ready(a.draft.token, len(a.held) != 0) || a.previewToken == a.draft.token {
		return
	}
	a.discardPreview()
	ctx, cancel := context.WithCancel(a.lifetimeContext)
	a.previewCancel = cancel
	a.previewToken, a.previewPending, a.previewReady = a.draft.token, true, false
	a.queuePreview(shortcutCommand{command: hotkeysettings.UICommand{
		Action: "preview", Combination: a.draft.combination, Target: a.recordTarget,
		PreviewToken: a.previewToken, ExpectedRevision: a.recordRevision,
		ExpectedGeneration: a.recordGeneration, ExpectedTargetRevision: a.recordTargetRevision,
	}, ctx: ctx, sourceGeneration: a.recordSourceGeneration})
}
