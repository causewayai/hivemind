package ghcheck

import "testing"

// seal returns no MAC for parts that do not marshal; that must not match an
// absent one.
func TestSealedFailsClosed(t *testing.T) {
	if sealed(SigningKey("t"), "", make(chan int)) {
		t.Error("an empty MAC matched parts that do not marshal")
	}
}
