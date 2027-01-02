package core

import "testing"

// DL-11 needs the reference for a retry, and nobody needs it after a good end.
func TestReleaseRefStaysWhileADownloadCanBeSent(t *testing.T) {
	for phase, want := range map[DownloadPhase]bool{
		DownloadWaiting: true, DownloadSending: true, DownloadUnclear: true, DownloadFollowing: true, DownloadNotAccepted: true, DownloadGivenUp: false,
	} {
		if !phase.Valid() || KeepsReleaseRef(phase, "") != want {
			t.Errorf("%s keeps the reference: %t, want %t", phase, !want, want)
		}
	}
	for state, want := range map[DownloadState]bool{DownloadDownloading: true, DownloadUnknown: true, DownloadFailed: true, DownloadFinished: false} {
		if KeepsReleaseRef(DownloadFollowing, state) != want {
			t.Errorf("a job that is %s keeps the reference: %t, want %t", state, !want, want)
		}
	}
	if DownloadPhase("other").Valid() {
		t.Error("an unknown phase is valid")
	}
}

// A second click makes no second job while the first one can still end well.
func TestOpenDownloads(t *testing.T) {
	for phase, want := range map[DownloadPhase]bool{DownloadWaiting: true, DownloadSending: true, DownloadUnclear: true, DownloadNotAccepted: false, DownloadGivenUp: false} {
		if got := (Download{Phase: phase}).Open(); got != want {
			t.Errorf("%s is open: %t, want %t", phase, got, want)
		}
	}
	for state, want := range map[DownloadState]bool{"": true, DownloadQueued: true, DownloadPaused: true, DownloadNeedsAttention: true, DownloadUnknown: true, DownloadFinished: false, DownloadFailed: false} {
		if got := (Download{Phase: DownloadFollowing, Look: DownloadLook{State: state}}).Open(); got != want {
			t.Errorf("a job that is %q is open: %t, want %t", state, got, want)
		}
	}
}
