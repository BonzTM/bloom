package harness

import "testing"

// Many installations get their address before any of them listens.
func TestFreeAddressGivesEachOneOnce(t *testing.T) {
	t.Parallel()
	given := map[string]bool{}
	for range 1000 {
		address, err := freeAddress(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if given[address] {
			t.Fatalf("%s was given twice", address)
		}
		given[address] = true
	}
}
