package product

import "runix/internal/waylandhotkey"

// recorderDraft is presentation state. Native registration and persistence stay in the controller.
type recorderDraft struct {
	token       uint64
	combination waylandhotkey.Combination
	valid       bool
	opening     bool
}

func (r *recorderDraft) reset(opening bool) {
	r.invalidate()
	r.combination = waylandhotkey.Combination{}
	r.valid = false
	r.opening = opening
}

func (r *recorderDraft) invalidate() { r.token++ }

func (r *recorderDraft) candidate(combination waylandhotkey.Combination) {
	r.invalidate()
	r.combination = combination
	r.valid = true
}

func (r *recorderDraft) release(held bool) {
	if !held {
		r.opening = false
	}
}

func (r *recorderDraft) ready(token uint64, held bool) bool {
	return token == r.token && r.valid && !r.opening && !held
}
