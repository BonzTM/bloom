package core

// Listing is a list from a media server, with the records in it that Bloom cannot use.
// A record that is not in Present is not proven absent, and one that is there is not
// proven to be the only one, unless Complete says so.
type Listing[T any] struct {
	present, unusable []T
}

// NewListing returns a list. Each unusable record holds what is still readable of it,
// and empty fields for what is not.
func NewListing[T any](present, unusable []T) Listing[T] {
	return Listing[T]{present: present, unusable: unusable}
}

// Present returns the records that Bloom can use.
func (l Listing[T]) Present() []T { return l.present }

// Unusable returns what is readable of the other records.
func (l Listing[T]) Unusable() []T { return l.unusable }

// Complete reports whether the list proves what is absent and what is unique.
func (l Listing[T]) Complete() bool { return len(l.unusable) == 0 }
