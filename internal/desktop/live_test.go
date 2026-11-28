package desktop

import (
	"os"
	"testing"
)

func TestLiveDetect(t *testing.T) {
	if os.Getenv("UKVM_LIVE") == "" {
		t.Skip("set UKVM_LIVE=1")
	}
	for _, s := range waylandSockets() {
		r, err := waylandDesktop(s)
		t.Logf("%s: %+v %v", s, r, err)
	}
	t.Logf("Detect: %v", Detect())
}
