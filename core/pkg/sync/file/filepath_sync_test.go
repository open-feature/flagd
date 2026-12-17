package file

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	msync "sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const (
	fetchFileName     = "to_fetch.json"
	fetchFileContents = "fetch me"
)

func TestSimpleReSync(t *testing.T) {
	fetchDirName := t.TempDir()
	source := filepath.Join(fetchDirName, fetchFileName)
	expectedDataSync := sync.DataSync{
		FlagData: "hello",
		Source:   source,
	}
	handler := Sync{
		URI:    source,
		Logger: logger.NewLogger(nil, false),
	}

	createFile(t, fetchDirName)
	writeToFile(t, fetchDirName, "hello")
	ctx := context.Background()
	dataSyncChan := make(chan sync.DataSync, 1)

	go func() {
		err := handler.ReSync(ctx, dataSyncChan)
		if err != nil {
			log.Fatalf("Error start sync: %s", err.Error())
			return
		}
	}()

	select {
	case s := <-dataSyncChan:
		if !reflect.DeepEqual(expectedDataSync, s) {
			t.Errorf("resync failed, incorrect datasync value, got %v want %v", s, expectedDataSync)
		}
	case <-time.After(5 * time.Second):
		t.Error("timed out waiting for datasync")
	}
}

func TestSimpleSync(t *testing.T) {
	readDirName := t.TempDir()
	updateDirName := t.TempDir()
	deleteDirName := t.TempDir()
	tests := map[string]struct {
		manipulationFuncs []func(t *testing.T)
		expectedDataSync  []sync.DataSync
		fetchDirName      string
	}{
		"simple-read": {
			fetchDirName: readDirName,
			manipulationFuncs: []func(t *testing.T){
				func(t *testing.T) {
					writeToFile(t, readDirName, fetchFileContents)
				},
			},
			expectedDataSync: []sync.DataSync{
				{
					FlagData: fetchFileContents,
					Source:   fmt.Sprintf("%s/%s", readDirName, fetchFileName),
				},
			},
		},
		"update-event": {
			fetchDirName: updateDirName,
			manipulationFuncs: []func(t *testing.T){
				func(t *testing.T) {
					writeToFile(t, updateDirName, fetchFileContents)
				},
				func(t *testing.T) {
					writeToFile(t, updateDirName, "new content")
				},
			},
			expectedDataSync: []sync.DataSync{
				{
					FlagData: fetchFileContents,
					Source:   fmt.Sprintf("%s/%s", updateDirName, fetchFileName),
				},
				{
					FlagData: "new content",
					Source:   fmt.Sprintf("%s/%s", updateDirName, fetchFileName),
				},
			},
		},
		"delete-event": {
			fetchDirName: deleteDirName,
			manipulationFuncs: []func(t *testing.T){
				func(t *testing.T) {
					writeToFile(t, deleteDirName, fetchFileContents)
				},
				func(t *testing.T) {
					deleteFile(t, deleteDirName, fetchFileName)
				},
			},
			expectedDataSync: []sync.DataSync{
				{
					FlagData: fetchFileContents,
					Source:   fmt.Sprintf("%s/%s", deleteDirName, fetchFileName),
				},
				{
					FlagData: defaultState,
					Source:   fmt.Sprintf("%s/%s", deleteDirName, fetchFileName),
				},
			},
		},
	}

	for test, tt := range tests {
		t.Run(test, func(t *testing.T) {
			createFile(t, tt.fetchDirName)

			ctx := context.Background()

			dataSyncChan := make(chan sync.DataSync, len(tt.expectedDataSync))

			syncHandler := Sync{
				URI:    fmt.Sprintf("%s/%s", tt.fetchDirName, fetchFileName),
				Logger: logger.NewLogger(nil, false),
				Mux:    &msync.RWMutex{},
			}

			go func() {
				err := syncHandler.Init(ctx)
				if err != nil {
					log.Fatalf("Error init sync: %s", err.Error())
					return
				}
				err = syncHandler.Sync(ctx, dataSyncChan)
				if err != nil {
					log.Fatalf("Error start sync: %s", err.Error())
					return
				}
			}()

			// file sync perform an initial fetch and then watch for file events
			init := <-dataSyncChan
			if init.FlagData != defaultState {
				t.Errorf("initial fetch for empty file expected to return default state: %s", defaultState)
			}

			for i, manipulation := range tt.manipulationFuncs {
				syncEvent := tt.expectedDataSync[i]
				manipulation(t)
				select {
				case data := <-dataSyncChan:
					if data.FlagData != syncEvent.FlagData {
						t.Errorf("expected content: %s, but received content: %s", syncEvent.FlagData, data.FlagData)
					}
					if data.Source != syncEvent.Source {
						t.Errorf("expected source: %s, but received source: %s", syncEvent.Source, data.Source)
					}
				case <-time.After(10 * time.Second):
					t.Errorf("event not found, timeout out after 10 seconds")
				}

				// validate readiness - readiness must not change
				if syncHandler.ready != true {
					t.Errorf("readiness must be set to true, but found: %t", syncHandler.ready)
				}
			}
		})
	}
}

func TestFilePathSync_Fetch(t *testing.T) {
	successDirName := t.TempDir()
	failureDirName := t.TempDir()
	tests := map[string]struct {
		fpSync         Sync
		handleResponse func(t *testing.T, fetched string, err error)
		fetchDirName   string
	}{
		"success": {
			fetchDirName: successDirName,
			fpSync: Sync{
				URI:    fmt.Sprintf("%s/%s", successDirName, fetchFileName),
				Logger: logger.NewLogger(nil, false),
			},
			handleResponse: func(t *testing.T, fetched string, err error) {
				if err != nil {
					t.Error(err)
				}

				if fetched != fetchFileContents {
					t.Errorf("expected fetched to be: '%s', got: '%s'", fetchFileContents, fetched)
				}
			},
		},
		"not found": {
			fetchDirName: failureDirName,
			fpSync: Sync{
				URI:    fmt.Sprintf("%s/%s", failureDirName, "not_found"),
				Logger: logger.NewLogger(nil, false),
			},
			handleResponse: func(t *testing.T, fetched string, err error) {
				if err == nil {
					t.Error("expected an error, got nil")
				}
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			createFile(t, tt.fetchDirName)
			writeToFile(t, tt.fetchDirName, fetchFileContents)

			data, err := tt.fpSync.fetch(context.Background())

			tt.handleResponse(t, data, err)
		})
	}
}

func TestIsReadySyncFlag(t *testing.T) {
	fetchDirName := t.TempDir()
	fpSync := Sync{
		URI:    fmt.Sprintf("%s/%s", fetchDirName, fetchFileName),
		Logger: logger.NewLogger(nil, false),
		Mux:    &msync.RWMutex{},
	}

	createFile(t, fetchDirName)
	writeToFile(t, fetchDirName, fetchFileContents)
	if fpSync.IsReady() != false {
		t.Errorf("expected not to be ready")
	}
	ctx := context.TODO()
	err := fpSync.Init(ctx)
	if err != nil {
		log.Printf("Error init sync: %s", err.Error())
		return
	}
	if fpSync.IsReady() != false {
		t.Errorf("expected not to be ready")
	}
	dataSyncChan := make(chan sync.DataSync, 1)

	go func() {
		err = fpSync.Sync(ctx, dataSyncChan)
		if err != nil {
			log.Fatalf("Error start sync: %s", err.Error())
			return
		}
	}()
	time.Sleep(1 * time.Second)
	if fpSync.IsReady() != true {
		t.Errorf("expected to be ready")
	}
}

func deleteFile(t *testing.T, dirName string, fileName string) {
	if err := os.Remove(fmt.Sprintf("%s/%s", dirName, fileName)); err != nil {
		t.Fatal(err)
	}
}

func createFile(t *testing.T, fetchDirName string) {
	f, err := os.Create(fmt.Sprintf("%s/%s", fetchDirName, fetchFileName))
	defer func(file *os.File) {
		if err := file.Close(); err != nil {
			log.Fatalf("close file: %v", err)
		}
	}(f)
	if err != nil {
		t.Fatal(err)
	}
}

func writeToFile(t *testing.T, fetchDirName, fileContents string) {
	file, err := os.OpenFile(fmt.Sprintf("%s/%s", fetchDirName, fetchFileName), os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer func(file *os.File) {
		if err := file.Close(); err != nil {
			log.Fatalf("close file: %v", err)
		}
	}(file)

	_, err = file.WriteAt([]byte(fileContents), 0)
	if err != nil {
		t.Fatal(err)
	}
}

// reAddMockWatcher is a file.Watcher whose Add fails the first addFailUntil calls, then succeeds
type reAddMockWatcher struct {
	addFailUntil int
	addErr       error
	addCalls     int
	removeErr    error
	watchList    []string
}

func (m *reAddMockWatcher) Close() error { return nil }

func (m *reAddMockWatcher) Add(name string) error {
	m.addCalls++
	if m.addCalls <= m.addFailUntil {
		return m.addErr
	}
	m.watchList = append(m.watchList, name)
	return nil
}

func (m *reAddMockWatcher) Remove(string) error         { return m.removeErr }
func (m *reAddMockWatcher) WatchList() []string         { return m.watchList }
func (m *reAddMockWatcher) Events() chan fsnotify.Event { return make(chan fsnotify.Event) }
func (m *reAddMockWatcher) Errors() chan error          { return make(chan error) }

func newReAddSync(w Watcher) *Sync {
	return &Sync{
		URI:     "/tmp/does-not-matter/flags.json",
		Logger:  logger.NewLogger(nil, false),
		watcher: w,
		Mux:     &msync.RWMutex{},
	}
}

// Happy path: file briefly absent (Add fails once) then restored -> watch re-established
func TestReAddWatcher_RetriesUntilSuccess(t *testing.T) {
	mw := &reAddMockWatcher{addFailUntil: 1, addErr: errors.New("no such file or directory")}
	fs := newReAddSync(mw)

	if err := fs.reAddWatcher(context.Background()); err != nil {
		t.Fatalf("expected watch to be re-established after a transient failure, got error: %v", err)
	}
	if mw.addCalls != 2 {
		t.Errorf("expected 2 Add attempts (1 fail + 1 success), got %d", mw.addCalls)
	}
	if len(mw.watchList) != 1 || mw.watchList[0] != fs.URI {
		t.Errorf("expected watch list to contain %q, got %v", fs.URI, mw.watchList)
	}
}

// Edge case: file truly deleted -> every Add fails, retry gives up and returns the last error
func TestReAddWatcher_ExhaustsAttempts(t *testing.T) {
	wantErr := errors.New("no such file or directory")
	mw := &reAddMockWatcher{addFailUntil: reAddMaxAttempts + 1, addErr: wantErr}
	fs := newReAddSync(mw)

	err := fs.reAddWatcher(context.Background())
	if err == nil {
		t.Fatal("expected an error after exhausting all re-add attempts, got nil")
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("expected the last Add error, got %v", err)
	}
	if mw.addCalls != reAddMaxAttempts {
		t.Errorf("expected exactly %d Add attempts, got %d", reAddMaxAttempts, mw.addCalls)
	}
}

// Cancellation: a cancelled context aborts the retry promptly
func TestReAddWatcher_ContextCancelled(t *testing.T) {
	mw := &reAddMockWatcher{addFailUntil: reAddMaxAttempts + 1, addErr: errors.New("no such file or directory")}
	fs := newReAddSync(mw)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled before the first backoff completes

	start := time.Now()
	err := fs.reAddWatcher(ctx)
	elapsed := time.Since(start)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if mw.addCalls >= reAddMaxAttempts {
		t.Errorf("expected retry to abort early, but it made %d attempts", mw.addCalls)
	}
	if elapsed >= reAddMaxAttempts*reAddBackoff {
		t.Errorf("expected prompt return on cancellation, took %s", elapsed)
	}
}

// TestNewFileSync_PollIntervalMs verifies the poll interval (in milliseconds) is threaded through the
// constructor so the FILEINFO watcher can use it.
func TestNewFileSync_PollIntervalMs(t *testing.T) {
	want := 250
	fs := NewFileSync("/tmp/flags.json", FILEINFO, want, logger.NewLogger(nil, false))

	if fs.pollIntervalMs != want {
		t.Errorf("expected pollIntervalMs %d, got %d", want, fs.pollIntervalMs)
	}
	if fs.watchType != FILEINFO {
		t.Errorf("expected watchType %q, got %q", FILEINFO, fs.watchType)
	}
	if fs.URI != "/tmp/flags.json" {
		t.Errorf("unexpected URI %q", fs.URI)
	}
}

// startSync runs Init and Sync on uri and returns the emitted data and the sync's logs;
// cleanup cancels the sync and requires Sync to return promptly
func startSync(t *testing.T, uri, watchType string) (<-chan sync.DataSync, *observer.ObservedLogs) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	core, logs := observer.New(zapcore.InfoLevel)
	fs := &Sync{
		URI:            uri,
		Logger:         logger.NewLogger(zap.New(core), false),
		Mux:            &msync.RWMutex{},
		watchType:      watchType,
		pollIntervalMs: 50,
	}
	if err := fs.Init(ctx); err != nil {
		cancel()
		t.Fatalf("init sync: %v", err)
	}
	dataSyncChan := make(chan sync.DataSync, 16)
	done := make(chan error, 1)
	go func() { done <- fs.Sync(ctx, dataSyncChan) }()
	t.Cleanup(func() {
		cancel()
		// well inside the re-add window, so a cancel during the retry must not wait it out
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("sync returned error: %v", err)
			}
		case <-time.After(reAddMaxAttempts * reAddBackoff / 2):
			t.Error("sync did not return promptly after cancel")
			<-done
		}
	})
	return dataSyncChan, logs
}

// waitForFlagData drains dataSyncChan until want arrives or timeout elapses
func waitForFlagData(t *testing.T, dataSyncChan <-chan sync.DataSync, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case data := <-dataSyncChan:
			if data.FlagData == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out after %s waiting for flag data %q", timeout, want)
		}
	}
}

// waitForLog waits until at least n log messages contain snippet
func waitForLog(t *testing.T, logs *observer.ObservedLogs, snippet string, n int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for logs.FilterMessageSnippet(snippet).Len() < n {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %d log(s) containing %q", timeout, n, snippet)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// a file deleted for longer than the re-add window and then recreated at the same path must still be synced, on every outage
func TestSync_FileRestoredAfterDelete(t *testing.T) {
	t.Parallel()
	for _, watchType := range []string{FSNOTIFY, FILEINFO} {
		t.Run(watchType, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			createFile(t, dir)
			writeToFile(t, dir, fetchFileContents)
			uri := filepath.Join(dir, fetchFileName)

			dataSyncChan, logs := startSync(t, uri, watchType)
			waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

			for cycle := 1; cycle <= 2; cycle++ {
				deleteFile(t, dir, fetchFileName)
				waitForFlagData(t, dataSyncChan, defaultState, 5*time.Second)
				// the re-add retry has given up, so only the restore ticker can pick the file up again
				waitForLog(t, logs, "error restoring watcher, file may have been deleted", cycle, 5*time.Second)
				if got := logs.FilterMessageSnippet("error restoring watcher").All()[cycle-1].ContextMap()["uri"]; got != uri {
					t.Errorf("expected uri field %q, got %v", uri, got)
				}

				content := fmt.Sprintf("restored content %d", cycle)
				if err := os.WriteFile(uri, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
				waitForFlagData(t, dataSyncChan, content, 5*time.Second)
			}
		})
	}
}

// while the file stays missing the failing restore attempts are warned about once, and cancel still returns promptly
func TestSync_FileMissingWarnsOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)

	uri := filepath.Join(dir, fetchFileName)
	dataSyncChan, logs := startSync(t, uri, FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

	deleteFile(t, dir, fetchFileName)
	waitForLog(t, logs, "unable to restore watch", 1, 5*time.Second)
	if got := logs.FilterMessageSnippet("unable to restore watch").All()[0].ContextMap()["uri"]; got != uri {
		t.Errorf("expected uri field %q, got %v", uri, got)
	}
	// let at least one more restore attempt fail
	time.Sleep(restoreWatchInterval * 3 / 2)
	if n := logs.FilterMessageSnippet("unable to restore watch").Len(); n != 1 {
		t.Errorf("expected 1 restore warning per outage, got %d", n)
	}
}

// cancelling while the re-add retry is in progress returns without waiting out the retry
func TestSync_CancelDuringReAdd(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)

	dataSyncChan, logs := startSync(t, filepath.Join(dir, fetchFileName), FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

	deleteFile(t, dir, fetchFileName)
	for deadline := time.Now().Add(5 * time.Second); logs.FilterMessage("filepath event").FilterField(zap.String("op", fsnotify.Remove.String())).Len() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the remove event")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// a non-atomic replace (delete then recreate) inside the re-add window is picked up by the retry
func TestSync_QuickReplaceWithinReAddWindow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)
	uri := filepath.Join(dir, fetchFileName)

	dataSyncChan, logs := startSync(t, uri, FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

	deleteFile(t, dir, fetchFileName)
	if err := os.WriteFile(uri, []byte("replaced content"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFlagData(t, dataSyncChan, "replaced content", 5*time.Second)
	if n := logs.FilterMessageSnippet("error restoring watcher").Len(); n != 0 {
		t.Errorf("expected the re-add retry to succeed, but it gave up %d time(s)", n)
	}
}

// kubelet updates a mounted ConfigMap by atomically swapping the ..data symlink to a new directory
func TestSync_KubeletConfigMapSwap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink := func(target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite(filepath.Join(dir, "..v1", fetchFileName), "configmap v1")
	mustSymlink("..v1", filepath.Join(dir, "..data"))
	mustSymlink(filepath.Join("..data", fetchFileName), filepath.Join(dir, fetchFileName))

	dataSyncChan, _ := startSync(t, filepath.Join(dir, fetchFileName), FSNOTIFY)
	waitForFlagData(t, dataSyncChan, "configmap v1", 5*time.Second)

	mustWrite(filepath.Join(dir, "..v2", fetchFileName), "configmap v2")
	mustSymlink("..v2", filepath.Join(dir, "..data_tmp"))
	if err := os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "..v1")); err != nil {
		t.Fatal(err)
	}
	waitForFlagData(t, dataSyncChan, "configmap v2", 5*time.Second)
}

// on linux the remove event is withheld while another process holds the deleted file open
func TestSync_FileRestoredWhileDeletedFileHeldOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)
	uri := filepath.Join(dir, fetchFileName)

	dataSyncChan, logs := startSync(t, uri, FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

	held, err := os.Open(uri)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	deleteFile(t, dir, fetchFileName)
	waitForFlagData(t, dataSyncChan, defaultState, 5*time.Second)
	// the deletion was seen (via chmod on linux, via the given-up re-add elsewhere), so the restore ticker is armed
	waitForLog(t, logs, "deleted", 1, 5*time.Second)

	if err := os.WriteFile(uri, []byte("restored content"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFlagData(t, dataSyncChan, "restored content", 5*time.Second)
}

func TestSync_ChmodDoesNotResync(t *testing.T) {
	t.Parallel()
	for _, watchType := range []string{FSNOTIFY, FILEINFO} {
		t.Run(watchType, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			createFile(t, dir)
			writeToFile(t, dir, fetchFileContents)
			uri := filepath.Join(dir, fetchFileName)

			dataSyncChan, _ := startSync(t, uri, watchType)
			waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

			if err := os.Chmod(uri, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case data := <-dataSyncChan:
				t.Fatalf("unexpected data sync after chmod: %q", data.FlagData)
			case <-time.After(500 * time.Millisecond):
			}

			// the watch is still live
			if err := os.WriteFile(uri, []byte("changed content"), 0o600); err != nil {
				t.Fatal(err)
			}
			waitForFlagData(t, dataSyncChan, "changed content", 5*time.Second)
		})
	}
}

// a chmod after the watched file is replaced is not mistaken for another replacement
func TestSync_ChmodAfterReplaceDoesNotResync(t *testing.T) {
	t.Parallel()
	for _, watchType := range []string{FSNOTIFY, FILEINFO} {
		t.Run(watchType, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			createFile(t, dir)
			writeToFile(t, dir, fetchFileContents)
			uri := filepath.Join(dir, fetchFileName)

			dataSyncChan, _ := startSync(t, uri, watchType)
			waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

			replacement := filepath.Join(dir, "replacement.json")
			if err := os.WriteFile(replacement, []byte("replaced content"), 0o644); err != nil {
				t.Fatal(err)
			}
			// fileinfo only reports a write when the mtime is strictly newer, which coarse-timestamp filesystems cannot guarantee
			later := time.Now().Add(time.Minute)
			if err := os.Chtimes(replacement, later, later); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, uri); err != nil {
				t.Fatal(err)
			}
			waitForFlagData(t, dataSyncChan, "replaced content", 5*time.Second)
			// a replace can raise more than one event (remove then create); let them settle before the chmod
			for settled := false; !settled; {
				select {
				case <-dataSyncChan:
				case <-time.After(300 * time.Millisecond):
					settled = true
				}
			}

			if err := os.Chmod(uri, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case data := <-dataSyncChan:
				t.Fatalf("unexpected data sync after chmod of the replaced file: %q", data.FlagData)
			case <-time.After(500 * time.Millisecond):
			}

			// the watch is still live
			if err := os.WriteFile(uri, []byte("changed content"), 0o600); err != nil {
				t.Fatal(err)
			}
			// stay ahead of the replacement's mtime so fileinfo sees this write
			if err := os.Chtimes(uri, later.Add(time.Minute), later.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			waitForFlagData(t, dataSyncChan, "changed content", 5*time.Second)
		})
	}
}

// the watched file is refreshed on restore, so a chmod of the restored file is not mistaken for a replacement
func TestSync_ChmodAfterRestoreDoesNotResync(t *testing.T) {
	t.Parallel()
	for _, watchType := range []string{FSNOTIFY, FILEINFO} {
		t.Run(watchType, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			createFile(t, dir)
			writeToFile(t, dir, fetchFileContents)
			uri := filepath.Join(dir, fetchFileName)

			dataSyncChan, _ := startSync(t, uri, watchType)
			waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

			deleteFile(t, dir, fetchFileName)
			waitForFlagData(t, dataSyncChan, defaultState, 5*time.Second)
			if err := os.WriteFile(uri, []byte("restored content"), 0o644); err != nil {
				t.Fatal(err)
			}
			waitForFlagData(t, dataSyncChan, "restored content", 5*time.Second)

			if err := os.Chmod(uri, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case data := <-dataSyncChan:
				t.Fatalf("unexpected data sync after chmod of the restored file: %q", data.FlagData)
			case <-time.After(500 * time.Millisecond):
			}
		})
	}
}

func TestSync_AtomicReplaceWhileOldFileHeldOpen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)
	uri := filepath.Join(dir, fetchFileName)

	dataSyncChan, _ := startSync(t, uri, FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)

	// while the old file is held open linux reports only a chmod, and the replacement already exists at the path
	held, err := os.Open(uri)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	tmp := filepath.Join(dir, "replacement.json")
	if err := os.WriteFile(tmp, []byte("replaced content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, uri); err != nil {
		t.Fatal(err)
	}
	waitForFlagData(t, dataSyncChan, "replaced content", 5*time.Second)

	// the watch must now follow the replacement, not the old file
	if err := os.WriteFile(uri, []byte("updated content"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFlagData(t, dataSyncChan, "updated content", 5*time.Second)
}

// inotifyWatchCount counts the inotify watches held by this process, or returns -1 where /proc is unavailable
func inotifyWatchCount(t *testing.T) int {
	t.Helper()
	paths, err := filepath.Glob("/proc/self/fdinfo/*")
	if err != nil || len(paths) == 0 {
		return -1
	}
	n := 0
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		n += strings.Count(string(data), "inotify wd:")
	}
	return n
}

// not parallel, so no other test adds or drops inotify watches while this one counts them
func TestSync_RepeatedReplaceWhileHeldOpenDoesNotLeakWatches(t *testing.T) {
	dir := t.TempDir()
	createFile(t, dir)
	writeToFile(t, dir, fetchFileContents)
	uri := filepath.Join(dir, fetchFileName)

	dataSyncChan, _ := startSync(t, uri, FSNOTIFY)
	waitForFlagData(t, dataSyncChan, fetchFileContents, 5*time.Second)
	before := inotifyWatchCount(t)
	if before < 0 {
		t.Skip("inotify watch count needs linux /proc")
	}

	for i := 0; i < 3; i++ {
		held, err := os.Open(uri)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		content := fmt.Sprintf("replacement %d", i)
		tmp := filepath.Join(dir, "replacement.json")
		if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, uri); err != nil {
			t.Fatal(err)
		}
		waitForFlagData(t, dataSyncChan, content, 5*time.Second)
	}

	if after := inotifyWatchCount(t); after != before {
		t.Errorf("expected %d inotify watches after replacing the held-open file, got %d", before, after)
	}
}

func TestRestoreWatch_RemoveErrors(t *testing.T) {
	tests := map[string]struct {
		removeErr error
		wantOK    bool
		wantAdds  int
	}{
		"watch present":      {removeErr: nil, wantOK: true, wantAdds: 1},
		"watch already gone": {removeErr: fmt.Errorf("fsnotify: %w", fsnotify.ErrNonExistentWatch), wantOK: true, wantAdds: 1},
		"remove fails":       {removeErr: errors.New("remove failed"), wantOK: false, wantAdds: 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mw := &reAddMockWatcher{removeErr: tt.removeErr}
			fs := newReAddSync(mw)
			warned := false
			if ok := fs.restoreWatch(&warned); ok != tt.wantOK {
				t.Errorf("expected restoreWatch to return %t, got %t", tt.wantOK, ok)
			}
			if mw.addCalls != tt.wantAdds {
				t.Errorf("expected %d Add calls, got %d", tt.wantAdds, mw.addCalls)
			}
			if warned == tt.wantOK {
				t.Errorf("expected warned %t, got %t", !tt.wantOK, warned)
			}
		})
	}
}

// handleEvent syncs on create and write, follows the replaced file for fileinfo, ignores other ops, and reports a cancel during remove
func TestHandleEvent(t *testing.T) {
	tests := map[string]struct {
		op          fsnotify.Op
		watchType   string
		cancelled   bool
		wantSync    bool
		wantExit    bool
		wantWatched bool
	}{
		"create fsnotify":         {op: fsnotify.Create, watchType: FSNOTIFY, wantSync: true},
		"write fsnotify":          {op: fsnotify.Write, watchType: FSNOTIFY, wantSync: true},
		"write fileinfo":          {op: fsnotify.Write, watchType: FILEINFO, wantSync: true, wantWatched: true},
		"remove":                  {op: fsnotify.Remove, watchType: FSNOTIFY, wantSync: true},
		"remove cancelled":        {op: fsnotify.Remove, watchType: FSNOTIFY, cancelled: true, wantExit: true},
		"rename does nothing":     {op: fsnotify.Rename, watchType: FSNOTIFY},
		"unknown op does nothing": {op: 0, watchType: FILEINFO},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			createFile(t, dir)
			writeToFile(t, dir, fetchFileContents)
			uri := filepath.Join(dir, fetchFileName)

			fs := newReAddSync(&reAddMockWatcher{})
			fs.URI = uri
			fs.watchType = tt.watchType

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelled {
				cancel()
			}
			dataSync := make(chan sync.DataSync, 1)
			restore := time.NewTicker(time.Hour)
			defer restore.Stop()
			warned := false

			exit := fs.handleEvent(ctx, dataSync, fsnotify.Event{Name: uri, Op: tt.op}, restore, &warned)

			if exit != tt.wantExit {
				t.Errorf("expected exit %t, got %t", tt.wantExit, exit)
			}
			if tt.op&(fsnotify.Create|fsnotify.Write) != 0 && (fs.watched != nil) != tt.wantWatched {
				t.Errorf("expected watched set %t, got %t", tt.wantWatched, fs.watched != nil)
			}
			select {
			case data := <-dataSync:
				if !tt.wantSync {
					t.Errorf("unexpected data sync %q", data.FlagData)
				} else if data.FlagData != fetchFileContents {
					t.Errorf("expected %q, got %q", fetchFileContents, data.FlagData)
				}
			default:
				if tt.wantSync {
					t.Error("expected a data sync")
				}
			}
		})
	}
}
