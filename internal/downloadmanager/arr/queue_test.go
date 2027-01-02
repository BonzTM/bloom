package arr

import (
	"context"
	"strconv"
	"testing"
)

// liveQueue is a queue that changes between the pages that Bloom reads.
type liveQueue struct {
	downloads []int
	between   func(*liveQueue)
	pages     int
	silent    bool // The manager does not say how many downloads there are.
}

func (q *liveQueue) read(context.Context, string) (QueuePage, error) {
	from := min(q.pages*queuePageSize, len(q.downloads))
	q.pages++
	page := QueuePage{}
	for _, number := range q.downloads[from:min(from+queuePageSize, len(q.downloads))] {
		page.Records = append(page.Records, QueueRecord{ID: strconv.Itoa(number), Item: "title-" + strconv.Itoa(number)})
	}
	if !q.silent {
		page.Total = new(int32(len(q.downloads)))
	}
	if q.between != nil {
		q.between(q)
	}
	return page, nil
}

// Spec 0006, OP-1: a title with a download never counts as one without.
func TestQueuedItemsKnowsWhenItMissedADownload(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		size     int
		silent   bool
		between  func(*liveQueue)
		complete bool
		pages    int
	}{
		"empty":                             {complete: true, pages: 1},
		"one full page":                     {size: 100, complete: true, pages: 1},
		"three pages":                       {size: 250, complete: true, pages: 3},
		"a download ends":                   {size: 150, pages: 2, between: func(q *liveQueue) { q.downloads = q.downloads[1:] }},
		"the manager sorts them again":      {size: 150, pages: 2, between: func(q *liveQueue) { q.downloads[0], q.downloads[120] = q.downloads[120], q.downloads[0] }},
		"the manager does not say how many": {size: 150, silent: true, pages: 1},
		"more than Bloom reads":             {size: maxQueuePages*queuePageSize + 1, pages: maxQueuePages},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			queue := &liveQueue{between: test.between, silent: test.silent}
			for number := range test.size {
				queue.downloads = append(queue.downloads, number)
			}
			got, err := QueuedItems(t.Context(), queue.read)
			if err != nil || got.Complete != test.complete || queue.pages != test.pages {
				t.Errorf("complete %t after %d pages (%v), want %t after %d", got.Complete, queue.pages, err, test.complete, test.pages)
			}
			if test.complete && len(got.Items) != test.size {
				t.Errorf("%d titles, want %d", len(got.Items), test.size)
			}
		})
	}
}
