package blob

import (
	"context"
	"errors"
	"log"
	stdsync "sync"
	"testing"
	"time"

	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
	"github.com/open-feature/flagd/core/pkg/sync/syncmetrics"
	synctesting "github.com/open-feature/flagd/core/pkg/sync/testing"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	msdk "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestBlobSync(t *testing.T) {
	tests := map[string]struct {
		scheme string
		bucket string
		object string
		// initial and changed content in the object's native format, along
		// with the JSON we expect flagd to publish for each.
		initialContent   string
		initialConverted string
		changedContent   string
		changedConverted string
	}{
		"json file type": {
			scheme:           "xyz",
			bucket:           "b",
			object:           "flags.json",
			initialContent:   "{\"flags\":{}}",
			initialConverted: "{\"flags\":{}}",
			changedContent:   "{\"flags\":{\"a\":{}}}",
			changedConverted: "{\"flags\":{\"a\":{}}}",
		},
		"yaml file type": {
			scheme:           "xyz",
			bucket:           "b",
			object:           "flags.yaml",
			initialContent:   "flags: []",
			initialConverted: "{\"flags\":[]}",
			changedContent:   "flags: {a: {}}",
			changedConverted: "{\"flags\":{\"a\":{}}}",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockPoller := synctesting.NewMockPoller()

			blobMock := NewMockBlob(tt.scheme)
			blobSync := &Sync{
				Bucket:     tt.scheme + "://" + tt.bucket,
				Object:     tt.object,
				BlobURLMux: blobMock.URLMux(),
				Poller:     mockPoller,
				Logger:     logger.NewLogger(nil, false),
			}

			ctx := context.Background()
			dataSyncChan := make(chan sync.DataSync, 1)

			blobMock.AddObject(tt.initialContent)

			go func() {
				err := blobSync.Sync(ctx, dataSyncChan)
				if err != nil {
					log.Fatalf("Error start sync: %s", err.Error())
					return
				}
			}()

			data := <-dataSyncChan // initial sync
			if data.FlagData != tt.initialConverted {
				t.Errorf("expected content: %s, but received content: %s", tt.initialConverted, data.FlagData)
			}
			// A genuine content change is published.
			tickWithConfigChange(t, mockPoller, dataSyncChan, blobMock, tt.changedContent, tt.changedConverted)
			// An unchanged object (matching ETag) is skipped.
			tickWithoutConfigChange(t, mockPoller, dataSyncChan)
			// A new ETag/ModTime but identical bytes is skipped by the body hash backstop.
			tickWithMetadataOnlyChange(t, mockPoller, dataSyncChan, blobMock, tt.changedContent)
			// Back to the original content is a genuine change again.
			tickWithConfigChange(t, mockPoller, dataSyncChan, blobMock, tt.initialContent, tt.initialConverted)
			tickWithoutConfigChange(t, mockPoller, dataSyncChan)
		})
	}
}

// tickWithConfigChange writes new content (bumping ETag/ModTime) and expects the change to be published.
func tickWithConfigChange(t *testing.T, mockPoller *synctesting.MockPoller, dataSyncChan chan sync.DataSync, blobMock *MockBlob, newContent, expectedConverted string) {
	blobMock.AddObject(newContent)
	mockPoller.Tick()
	select {
	case data, ok := <-dataSyncChan:
		if ok {
			if data.FlagData != expectedConverted {
				t.Errorf("expected content: %s, but received content: %s", expectedConverted, data.FlagData)
			}
		} else {
			t.Errorf("data channel unexpectedly closed")
		}
	default:
		t.Errorf("data channel has no expected update")
	}
}

// tickWithoutConfigChange ticks without touching the object; the matching ETag means nothing is fetched or published.
func tickWithoutConfigChange(t *testing.T, mockPoller *synctesting.MockPoller, dataSyncChan chan sync.DataSync) {
	mockPoller.Tick()
	expectNoUpdate(t, dataSyncChan)
}

// tickWithMetadataOnlyChange rewrites the object with identical bytes, bumping ETag/ModTime;
// the body hash backstop must recognize the content is unchanged and skip publishing.
func tickWithMetadataOnlyChange(t *testing.T, mockPoller *synctesting.MockPoller, dataSyncChan chan sync.DataSync, blobMock *MockBlob, sameContent string) {
	blobMock.AddObject(sameContent)
	mockPoller.Tick()
	expectNoUpdate(t, dataSyncChan)
}

func expectNoUpdate(t *testing.T, dataSyncChan chan sync.DataSync) {
	select {
	case data, ok := <-dataSyncChan:
		if ok {
			t.Errorf("unexpected update: %s", data.FlagData)
		} else {
			t.Errorf("data channel unexpectedly closed")
		}
	default:
	}
}

func TestReSync(t *testing.T) {
	const (
		scheme = "xyz"
		bucket = "b"
		object = "flags.json"
	)
	mockPoller := synctesting.NewMockPoller()

	blobMock := NewMockBlob(scheme)
	blobSync := &Sync{
		Bucket:     scheme + "://" + bucket,
		Object:     object,
		BlobURLMux: blobMock.URLMux(),
		Poller:     mockPoller,
		Logger:     logger.NewLogger(nil, false),
	}

	ctx := context.Background()
	dataSyncChan := make(chan sync.DataSync, 1)

	config := "my-config"
	blobMock.AddObject(config)

	err := blobSync.ReSync(ctx, dataSyncChan)
	if err != nil {
		log.Fatalf("Error start sync: %s", err.Error())
		return
	}

	data := <-dataSyncChan
	if data.FlagData != config {
		t.Errorf("expected content: %s, but received content: %s", config, data.FlagData)
	}
}

// runSync performs a single change-detecting sync and reports whether the full
// object was fetched and whether anything was published.
func runSync(t *testing.T, s *Sync, blobMock *MockBlob, ch chan sync.DataSync) (fetched, published bool, data string) {
	t.Helper()
	before := blobMock.Reads()
	if err := s.sync(context.Background(), ch, false); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	fetched = blobMock.Reads() > before
	select {
	case d := <-ch:
		published = true
		data = d.FlagData
	default:
	}
	return fetched, published, data
}

func TestBlobSync_ReSync_DoesNotCauseFakeChange(t *testing.T) {
	t1 := time.Now()
	t2 := t1.Add(time.Second)

	body1 := "{\"flags\":{\"a\":{}}}"
	body2 := "{\"flags\":{\"b\":{}}}"

	blobMock := NewMockBlob("fake")
	blobMock.SetObject("v1", t1, body1)
	s := &Sync{
		Bucket:     "fake://bucket",
		Object:     "flags.json",
		BlobURLMux: blobMock.URLMux(),
		Logger:     logger.NewLogger(nil, false),
	}
	ch := make(chan sync.DataSync, 1)

	// Baseline regular sync establishes the ETag/ModTime/body hash.
	fetched, published, data := runSync(t, s, blobMock, ch)
	if !fetched || !published || data != body1 {
		t.Fatalf("baseline sync: expected fetch+publish of %q, got fetched=%v published=%v data=%q",
			body1, fetched, published, data)
	}

	blobMock.SetObject("v2", t2, body2)

	// ReSync publishes the current content unconditionally.
	if err := s.ReSync(context.Background(), ch); err != nil {
		t.Fatalf("ReSync failed: %v", err)
	}
	select {
	case d := <-ch:
		if d.FlagData != body2 {
			t.Fatalf("ReSync: expected published content %q, got %q", body2, d.FlagData)
		}
	default:
		t.Fatalf("ReSync: expected a publish")
	}

	// The next regular poll observes the same, still-unchanged content.
	// It must fetch (ETag differs from last regular sync) but must
	// NOT republish, since the body matches what ReSync sent.
	fetched, published, data = runSync(t, s, blobMock, ch)
	if !fetched {
		t.Errorf("expected the next regular poll to fetch due to the stale recorded ETag")
	}
	if published {
		t.Errorf("expected no publish (fake change), got data=%q", data)
	}
}

func TestBlobSync_SyncAndResync(t *testing.T) {
	t0 := time.Now()
	t1 := t0.Add(time.Second)

	body1 := "{\"flags\":{\"a\":{}}}"
	body2 := "{\"flags\":{\"b\":{}}}"

	blobMock := NewMockBlob("fake")
	blobMock.SetObject("v1", t0, body1)
	s := &Sync{
		Bucket:     "fake://bucket",
		Object:     "flags.json",
		BlobURLMux: blobMock.URLMux(),
		Logger:     logger.NewLogger(nil, false),
	}
	ch := make(chan sync.DataSync, 1)

	// Initial sync fetches and publishes
	fetched, published, data := runSync(t, s, blobMock, ch)
	if !fetched || !published || data != body1 {
		t.Fatalf("initial sync: expected fetch+publish of %q, got fetched=%v published=%v data=%q",
			body1, fetched, published, data)
	}

	// A change is fetched and published
	blobMock.SetObject("v2", t1, body2)
	fetched, published, data = runSync(t, s, blobMock, ch)
	if !fetched || !published || data != body2 {
		t.Fatalf("change sync: expected fetch+publish of %q, got fetched=%v published=%v data=%q",
			body2, fetched, published, data)
	}

	// An identical tick is not fetched and published
	fetched, published, data = runSync(t, s, blobMock, ch)
	if fetched || published {
		t.Errorf("identical tick: expected no fetch and no publish, got fetched=%v published=%v (data=%q)",
			fetched, published, data)
	}
}

func TestBlobSync_ChangeDetection(t *testing.T) {
	t0 := time.Now()
	t1 := t0.Add(time.Second)

	body1 := "{\"flags\":{\"a\":{}}}"
	body2 := "{\"flags\":{\"b\":{}}}"

	type state struct {
		etag    string
		modTime time.Time
		content string
	}

	tests := map[string]struct {
		base        state
		next        state
		wantFetch   bool
		wantPublish bool
		wantData    string
	}{
		"ETag unchanged -> no fetch, no publish": {
			base:        state{etag: "v1", modTime: t0, content: body1},
			next:        state{etag: "v1", modTime: t0, content: body1},
			wantFetch:   false,
			wantPublish: false,
		},
		"ETag changed, ModTime bumped, body identical -> fetch but no publish": {
			base:        state{etag: "v1", modTime: t0, content: body1},
			next:        state{etag: "v2", modTime: t1, content: body1},
			wantFetch:   true,
			wantPublish: false,
		},
		"ETag absent, ModTime unchanged -> no fetch, no publish": {
			base:        state{etag: "", modTime: t0, content: body1},
			next:        state{etag: "", modTime: t0, content: body1},
			wantFetch:   false,
			wantPublish: false,
		},
		"ETag absent, ModTime bumped, body identical -> fetch but no publish": {
			base:        state{etag: "", modTime: t0, content: body1},
			next:        state{etag: "", modTime: t1, content: body1},
			wantFetch:   true,
			wantPublish: false,
		},
		"ETag absent, ModTime bumped, body changed -> fetch and publish": {
			base:        state{etag: "", modTime: t0, content: body1},
			next:        state{etag: "", modTime: t1, content: body2},
			wantFetch:   true,
			wantPublish: true,
			wantData:    body2,
		},
		"ETag changed, body changed -> fetch and publish": {
			base:        state{etag: "v1", modTime: t0, content: body1},
			next:        state{etag: "v2", modTime: t1, content: body2},
			wantFetch:   true,
			wantPublish: true,
			wantData:    body2,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			blobMock := NewMockBlob("fake")
			blobMock.SetObject(tt.base.etag, tt.base.modTime, tt.base.content)
			s := &Sync{
				Bucket:     "fake://bucket",
				Object:     "flags.json",
				BlobURLMux: blobMock.URLMux(),
				Logger:     logger.NewLogger(nil, false),
			}
			ch := make(chan sync.DataSync, 1)

			// Baseline sync establishes the cached ETag/ModTime/body hash.
			fetched, published, data := runSync(t, s, blobMock, ch)
			if !fetched || !published || data != tt.base.content {
				t.Fatalf("baseline sync: expected fetch+publish of %q, got fetched=%v published=%v data=%q",
					tt.base.content, fetched, published, data)
			}

			// Apply the scenario's next observed state.
			blobMock.SetObject(tt.next.etag, tt.next.modTime, tt.next.content)

			fetched, published, data = runSync(t, s, blobMock, ch)
			if fetched != tt.wantFetch {
				t.Errorf("fetch: expected %v, got %v", tt.wantFetch, fetched)
			}
			if published != tt.wantPublish {
				t.Errorf("publish: expected %v, got %v (data=%q)", tt.wantPublish, published, data)
			}
			if tt.wantPublish && data != tt.wantData {
				t.Errorf("published data: expected %q, got %q", tt.wantData, data)
			}
		})
	}
}

// runs sync and ReSync concurrently on a single blob to detect races due to missing locks
func TestBlobSync_ConcurrentChanges(t *testing.T) {
	blobMock := NewMockBlob("fake")
	blobMock.SetObject("v1", time.Now(), "{\"flags\":{\"a\":{}}}")
	s := &Sync{
		Bucket:     "fake://bucket",
		Object:     "flags.json",
		BlobURLMux: blobMock.URLMux(),
		Logger:     logger.NewLogger(nil, false),
	}

	// Drain published data so publishing syncs never block on the channel.
	ch := make(chan sync.DataSync)
	go func() {
		for range ch {
		}
	}()

	// run a bunch of sync/ReSyncs on the same blob
	// will break under --race if we remove locks
	ctx := context.Background()
	var wg stdsync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if err := s.sync(ctx, ch, false); err != nil {
					t.Errorf("sync failed: %v", err)
					return
				}
				if err := s.ReSync(ctx, ch); err != nil {
					t.Errorf("ReSync failed: %v", err)
					return
				}
			}
		}()
	}

	wg.Wait()
	close(ch) // all sends are done; stop the drainer
}

// pollCounts collects the feature_flag.flagd.sync.client.poll counter by result.
func pollCounts(t *testing.T, reader *msdk.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	counts := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "feature_flag.flagd.sync.client.poll" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				result, _ := dp.Attributes.Value(attribute.Key(syncmetrics.AttrResult))
				uri, _ := dp.Attributes.Value(attribute.Key(syncmetrics.AttrURI))
				typ, _ := dp.Attributes.Value(attribute.Key(syncmetrics.AttrType))
				require.Equal(t, "xyz://b/flags.json", uri.AsString())
				require.Equal(t, syncmetrics.SourceBlob, typ.AsString())
				counts[result.AsString()] = dp.Value
			}
		}
	}
	return counts
}

func TestBlobSync_RecordsPollResult(t *testing.T) {
	reader := msdk.NewManualReader()
	recorder := syncmetrics.NewRecorder(msdk.NewMeterProvider(msdk.WithReader(reader)))

	mockPoller := synctesting.NewMockPoller()
	blobMock := NewMockBlob("xyz")
	blobSync := &Sync{
		Bucket:              "xyz://b/",
		Object:              "flags.json",
		BlobURLMux:          blobMock.URLMux(),
		Poller:              mockPoller,
		Logger:              logger.NewLogger(nil, false),
		SyncMetricsRecorder: recorder,
	}
	ch := make(chan sync.DataSync, 1)
	blobMock.AddObject("{\"flags\":{}}")

	// The initial fetch is not a scheduled poll and must not be counted.
	require.NoError(t, blobSync.Sync(context.Background(), ch))
	<-ch
	require.Empty(t, pollCounts(t, reader))

	// A poll that publishes a change is ok.
	tickWithConfigChange(t, mockPoller, ch, blobMock, "{\"flags\":{\"a\":{}}}", "{\"flags\":{\"a\":{}}}")
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 1}, pollCounts(t, reader))

	// A poll that finds the object unchanged is still ok.
	tickWithoutConfigChange(t, mockPoller, ch)
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 2}, pollCounts(t, reader))

	// A failing poll is an error.
	blobMock.SetAttributesError(errors.New("bucket unreachable"))
	mockPoller.Tick()
	expectNoUpdate(t, ch)
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 2, syncmetrics.ResultError: 1}, pollCounts(t, reader))

	// Recovery goes back to ok.
	blobMock.SetAttributesError(nil)
	tickWithoutConfigChange(t, mockPoller, ch)
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 3, syncmetrics.ResultError: 1}, pollCounts(t, reader))

	// ReSync is not a scheduled poll and must not be counted.
	require.NoError(t, blobSync.ReSync(context.Background(), ch))
	<-ch
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 3, syncmetrics.ResultError: 1}, pollCounts(t, reader))
}
