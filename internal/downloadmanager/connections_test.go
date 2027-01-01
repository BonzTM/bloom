package downloadmanager

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

// pagedStore lists managers by name, as the real store does.
type pagedStore struct {
	serviceStore

	managers []core.DownloadManager
	getErr   error
}

func (s *pagedStore) ListDownloadManagers(_ context.Context, after string, size int) ([]core.DownloadManager, error) {
	first := slices.IndexFunc(s.managers, func(m core.DownloadManager) bool { return core.MediaServerNameKey(m.Name) > after })
	if first < 0 {
		return nil, nil
	}
	return s.managers[first:min(first+size, len(s.managers))], nil
}

func (s *pagedStore) GetDownloadManager(context.Context, string) (core.DownloadManagerRecord, error) {
	return core.DownloadManagerRecord{DownloadManager: s.managers[0]}, s.getErr
}

// lightAdapter fails a full probe, so a check that passes did not make one.
type lightAdapter struct {
	serviceAdapter

	err error
}

func (a *lightAdapter) CheckAccess(context.Context) error { return a.err }

func checkedService(t *testing.T, count int, adapter core.DownloadManagerAdapter) *Service {
	t.Helper()
	store := &pagedStore{}
	for number := range count {
		store.managers = append(store.managers, core.DownloadManager{ID: fmt.Sprint("id-", number), Name: fmt.Sprintf("Radarr %04d", number)})
	}
	service, err := NewService(store, store, &serviceCipher{}, &serviceFactory{adapter: adapter}, testutil.NewFakeClock(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestConnectionsListsEveryPage(t *testing.T) {
	for _, count := range []int{0, 1, connectionPageSize, 2*connectionPageSize + 1} {
		connections, err := checkedService(t, count, nil).Connections(t.Context())
		if err != nil || len(connections) != count {
			t.Fatalf("Connections = %d, %v, want %d", len(connections), err, count)
		}
		for number, connection := range connections {
			want := core.Connection{Kind: core.ConnectionDownloadManager, ID: fmt.Sprint("id-", number), Name: fmt.Sprintf("Radarr %04d", number)}
			if connection != want {
				t.Fatalf("connection %d = %+v, want %+v", number, connection, want)
			}
		}
	}
}

func TestCheckConnectionMakesTheLightCall(t *testing.T) {
	heavy := serviceAdapter{probeErr: errors.New("a check must not read all options")}
	if err := checkedService(t, 1, &lightAdapter{serviceAdapter: heavy}).CheckConnection(t.Context(), "id-0"); err != nil {
		t.Errorf("CheckConnection: %v", err)
	}
	refused := &core.DownloadManagerError{Kind: core.DownloadManagerUnauthorized}
	err := checkedService(t, 1, &lightAdapter{err: refused}).CheckConnection(t.Context(), "id-0")
	if !errors.Is(err, refused) {
		t.Errorf("CheckConnection = %v, want the classified failure", err)
	}
	if err := checkedService(t, 1, &heavy).CheckConnection(t.Context(), "id-0"); err == nil {
		t.Error("an adapter without the light call was not probed")
	}
}

// Only an error of the manager itself has the type that says so.
func TestCheckConnectionDoesNotBlameTheManagerForTheDatabase(t *testing.T) {
	service := checkedService(t, 1, &lightAdapter{})
	store, ok := service.reader.(*pagedStore)
	if !ok {
		t.Fatal("the service has another store")
	}
	store.getErr = context.DeadlineExceeded
	err := service.CheckConnection(t.Context(), "id-0")
	if _, blamed := errors.AsType[*core.DownloadManagerError](err); blamed || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("CheckConnection = %v, want the failure of the database as it is", err)
	}
}
