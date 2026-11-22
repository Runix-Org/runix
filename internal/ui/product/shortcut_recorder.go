package product

import (
	"time"

	"runix/internal/waylandhotkey"
)

const recorderDelay = 1500 * time.Millisecond

// recorderDraft is presentation state. Native registration and persistence stay in the controller.
type recorderDraft struct {
	token       uint64
	combination waylandhotkey.Combination
	valid       bool
	opening     bool
	deadline    time.Time
}

func (r *recorderDraft) reset(opening bool) {
	r.invalidate()
	r.combination = waylandhotkey.Combination{}
	r.valid = false
	r.opening = opening
}

func (r *recorderDraft) invalidate() {
	r.token++
	r.deadline = time.Time{}
}

func (r *recorderDraft) candidate(combination waylandhotkey.Combination) {
	r.invalidate()
	r.combination = combination
	r.valid = true
}

func (r *recorderDraft) release(now time.Time, held bool) {
	if held {
		return
	}
	r.opening = false
	if r.valid && r.deadline.IsZero() {
		r.deadline = now.Add(recorderDelay)
	}
}

func (r *recorderDraft) ready(token uint64, held bool) bool {
	return token == r.token && r.valid && !r.opening && !held && !r.deadline.IsZero()
}

func (r *recorderDraft) due(now time.Time, token uint64, held bool) bool {
	return r.ready(token, held) && !now.Before(r.deadline)
}
