package test

// ProgressKind classifies a test-run progress event.
type ProgressKind int

const (
	ProgressStart ProgressKind = iota
	ProgressStep
	ProgressDone
	ProgressError
	// ProgressCommitMessage carries the suggested commit message of a
	// multi-package bump before the commit is made; the parent (larry manage)
	// may reply with an edited message on stdin.
	ProgressCommitMessage
)

// StepState is the state of one checklist entry.
type StepState int

// StepRunning starts at 1 so the zero value stays "unset" — no producer
// emits a step event without an explicit state.
const (
	StepRunning StepState = iota + 1
	StepDone
	StepFailed
)

// ProgressEvent reports coarse test progress. Local runs invoke ebuild once,
// so their phases are reported as a planned list and marked done together;
// container runs report podman check, image build, and emerge separately.
type ProgressEvent struct {
	Kind    ProgressKind
	Steps   []string  // ProgressStart: ordered checklist entries
	Step    string    // ProgressStep: which entry changed
	State   StepState // ProgressStep: its new state
	Message string    // optional human-readable detail; ProgressCommitMessage: the suggested message
	Err     error     // ProgressError
}

// ProgressFunc receives progress events. Implementations must tolerate being
// called from the goroutine running the test.
type ProgressFunc func(ProgressEvent)

func reportProgress(fn ProgressFunc, ev ProgressEvent) {
	if fn != nil {
		fn(ev)
	}
}
