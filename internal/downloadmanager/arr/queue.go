package arr

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	queuePageSize = 100
	maxQueuePages = 50
)

// QueueRecord is one download: its own identifier, and the one of its title.
type QueueRecord struct {
	ID, Item string
}

// QueuePage is one page of a queue. Total is how many downloads there are, or nil when
// the manager did not say.
type QueuePage struct {
	Records []QueueRecord
	Total   *int32
}

// QueuedItems reads the whole queue, page by page. Radarr and Sonarr differ only in the
// field of the title, which the caller decodes. A download that ends between two pages
// moves the later ones up, and one of them is then on no page. So the queue is complete
// only when its size stayed the same and each download was there once. In a queue with
// more than one page, a download that ends and another that begins between the same two
// pages stay unseen.
func QueuedItems(
	ctx context.Context, read func(ctx context.Context, path string) (QueuePage, error),
) (core.DownloadQueue, error) {
	queue := core.DownloadQueue{Items: make(map[string]struct{})}
	seen := make(map[string]struct{})
	total := -1
	for page := 1; page <= maxQueuePages; page++ {
		found, err := read(ctx, fmt.Sprintf("/api/v3/queue?page=%d&pageSize=%d", page, queuePageSize))
		if err != nil {
			return core.DownloadQueue{}, err
		}
		for _, record := range found.Records {
			seen[record.ID] = struct{}{}
			if record.Item != "" {
				queue.Items[record.Item] = struct{}{}
			}
		}
		if found.Total == nil || total >= 0 && int(*found.Total) != total {
			return queue, nil
		}
		total = int(*found.Total)
		if page*queuePageSize >= total {
			queue.Complete = len(seen) == total
			return queue, nil
		}
	}
	return queue, nil
}
