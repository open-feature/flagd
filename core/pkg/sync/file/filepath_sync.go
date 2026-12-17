package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	msync "sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
	"github.com/open-feature/flagd/core/pkg/sync/syncmetrics"
	"github.com/open-feature/flagd/core/pkg/utils"
	"go.uber.org/zap"
)

const (
	FSNOTIFY = "fsnotify"
	FILEINFO = "fileinfo"
)

const (
	// bounded re-add attempts after a remove event; 6 x 200ms backoff = ~1s window to survive a non-atomic replace (delete then recreate)
	reAddMaxAttempts = 6
	// delay between re-add attempts
	reAddBackoff = 200 * time.Millisecond
	// delay between attempts to re-watch a deleted file, so it is picked up again once recreated
	restoreWatchInterval = time.Second
)

type Watcher interface {
	Close() error
	Add(name string) error
	Remove(name string) error
	WatchList() []string
	Events() chan fsnotify.Event
	Errors() chan error
}

type Sync struct {
	URI    string
	Logger *logger.Logger
	// watchType indicates how to watch the file FSNOTIFY|FILEINFO
	watchType      string
	pollIntervalMs int
	watcher        Watcher
	// watched is the file the current watch is on; nil when unknown
	watched os.FileInfo
	ready   bool
	Mux     *msync.RWMutex

	// SyncMetricsRecorder is the source-agnostic client-side sync-metrics recorder. Nil is safe.
	SyncMetricsRecorder *syncmetrics.Recorder
}

func NewFileSync(uri string, watchType string, pollIntervalMs int, logger *logger.Logger) *Sync {
	return &Sync{
		URI:            uri,
		watchType:      watchType,
		pollIntervalMs: pollIntervalMs,
		Logger:         logger,
		Mux:            &msync.RWMutex{},
	}
}

// default state is used to prevent EOF errors when handling filepath delete events + empty files
const defaultState = "{}"

func (fs *Sync) ReSync(ctx context.Context, dataSync chan<- sync.DataSync) error {
	fs.sendDataSync(ctx, dataSync)
	return nil
}

func (fs *Sync) Init(ctx context.Context) error {
	fs.Logger.Info("Starting filepath sync notifier")

	switch fs.watchType {
	case FSNOTIFY, "":
		w, err := NewFSNotifyWatcher()
		if err != nil {
			return fmt.Errorf("error creating fsnotify watcher: %w", err)
		}
		fs.watcher = w
	case FILEINFO:
		w := NewFileInfoWatcher(ctx, fs.pollIntervalMs, fs.Logger)
		fs.watcher = w
	default:
		return fmt.Errorf("unknown watcher type: '%s'", fs.watchType)
	}

	if err := fs.addWatch(); err != nil {
		return fmt.Errorf("error adding watcher %s: %w", fs.URI, err)
	}
	return nil
}

func (fs *Sync) IsReady() bool {
	fs.Mux.RLock()
	defer fs.Mux.RUnlock()
	return fs.ready
}

func (fs *Sync) setReady(val bool) {
	fs.Mux.Lock()
	defer fs.Mux.Unlock()
	fs.ready = val
}

func (fs *Sync) Sync(ctx context.Context, dataSync chan<- sync.DataSync) error {
	defer fs.watcher.Close()
	// restore ticks only while the watched file is deleted: Reset arms it, Stop disarms it
	restore := time.NewTicker(restoreWatchInterval)
	restore.Stop()
	defer restore.Stop()
	// restoreWarned limits the restore Add failure warning to once per outage
	restoreWarned := false
	fs.Logger.Info(fmt.Sprintf("starting sync from %s", fs.URI))
	fs.Logger.Debug(fmt.Sprintf("initial fetch from %s", fs.URI))
	fs.sendDataSync(ctx, dataSync)
	fs.setReady(true)
	fs.Logger.Debug(fmt.Sprintf("watching %s for changes", fs.URI))
	for {
		select {
		case event, ok := <-fs.watcher.Events():
			if !ok {
				fs.Logger.Info("filepath notifier closed")
				return errors.New("filepath notifier closed")
			}

			if fs.handleEvent(ctx, dataSync, event, restore, &restoreWarned) {
				fs.Logger.Debug("exiting file watcher")
				return nil
			}

		case <-restore.C:
			// the file is still missing until Add succeeds; keep retrying on the next tick
			if fs.restoreWatch(&restoreWarned) {
				restore.Stop()
				fs.Logger.Info("watch restored", zap.String("uri", fs.URI))
				fs.sendDataSync(ctx, dataSync)
			}
		case err, ok := <-fs.watcher.Errors():
			if !ok {
				fs.setReady(false)
				return errors.New("watcher error")
			}

			fs.Logger.Error(err.Error())
		case <-ctx.Done():
			fs.Logger.Debug("exiting file watcher")
			return nil
		}
	}
}

// handleEvent dispatches one watcher event. It reports whether ctx was cancelled while handling it.
func (fs *Sync) handleEvent(
	ctx context.Context, dataSync chan<- sync.DataSync, event fsnotify.Event, restore *time.Ticker, warned *bool,
) bool {
	fs.Logger.Info("filepath event", zap.String("name", event.Name), zap.String("op", event.Op.String()))
	switch {
	case event.Has(fsnotify.Create) || event.Has(fsnotify.Write):
		if fs.watchType == FILEINFO {
			// fileinfo polls the path, so a replacement arrives as a write; follow it so a later chmod is not
			// mistaken for a replacement
			fs.watched = fs.statURI()
		}
		fs.sendDataSync(ctx, dataSync)
	case event.Has(fsnotify.Remove):
		fs.handleRemove(ctx, dataSync, restore, warned)
		return ctx.Err() != nil
	case event.Has(fsnotify.Chmod):
		fs.handleChmod(ctx, dataSync, restore, warned)
	}
	return false
}

// handleRemove re-adds the watch after a remove event and syncs. It skips the sync when ctx is cancelled during the re-add wait.
func (fs *Sync) handleRemove(ctx context.Context, dataSync chan<- sync.DataSync, restore *time.Ticker, warned *bool) {
	// K8s exposes config maps as symlinks.
	// Updates cause a remove event, we need to re-add the watcher in this case.
	// a non-atomic replace (delete then recreate) leaves the file briefly absent; retry so we don't drop the watch
	err := fs.reAddWatcher(ctx)
	switch {
	case ctx.Err() != nil:
		return
	case err != nil:
		// the watcher could not be re-added, so the file must have been deleted
		fs.Logger.Error("error restoring watcher, file may have been deleted", zap.String("uri", fs.URI), zap.Error(err))
		fs.sendDataSync(ctx, dataSync)
		restore.Reset(restoreWatchInterval)
		return
	}
	restore.Stop()
	*warned = false

	// Counterintuitively, remove events are the only meaningful ones seen in K8s.
	// K8s handles mounted ConfigMap updates by modifying symbolic links, which is an atomic operation.
	// At the point the remove event is fired, we have our new data, so we can send it down the channel.
	fs.sendDataSync(ctx, dataSync)
}

// handleChmod infers deletion or replacement from a chmod event. On linux the REMOVE event will not fire
// until all file descriptors are closed, so os.Stat is used to tell what is now at the path.
func (fs *Sync) handleChmod(ctx context.Context, dataSync chan<- sync.DataSync, restore *time.Ticker, warned *bool) {
	info, err := os.Stat(fs.URI)
	switch {
	case errors.Is(err, os.ErrNotExist):
		fs.Logger.Error("file has been deleted", zap.String("uri", fs.URI), zap.Error(err))
		// the watched file is gone; forget it so a chmod after the path is recreated is not matched against it
		fs.watched = nil
		fs.sendDataSync(ctx, dataSync)
		// the remove event may never arrive while another process holds the file open
		restore.Reset(restoreWatchInterval)
	case err == nil:
		// same file, only its metadata changed
		if fs.watched != nil && os.SameFile(fs.watched, info) {
			return
		}
		// a replacement may already be at the path while the old file is held open; watch the file that is there now
		if !fs.restoreWatch(warned) {
			restore.Reset(restoreWatchInterval)
			return
		}
		restore.Stop()
		fs.sendDataSync(ctx, dataSync)
	case err != nil:
		// neither deleted nor stat-able (permissions, a parent path component replaced by a file); nothing to infer
		fs.Logger.Warn("unable to stat file after chmod", zap.String("uri", fs.URI), zap.Error(err))
	}
}

// restoreWatch replaces the watch for fs.URI and reports whether it succeeded. A failure is warned about once
// per outage; warned resets on success.
func (fs *Sync) restoreWatch(warned *bool) bool {
	// drop any watch still on a replaced file that is held open, so repeated replacements do not leak inotify watches
	err := fs.watcher.Remove(fs.URI)
	if err == nil || errors.Is(err, fsnotify.ErrNonExistentWatch) {
		err = fs.addWatch()
	}
	if err != nil {
		if !*warned {
			fs.Logger.Warn("unable to restore watch, retrying", zap.String("uri", fs.URI), zap.Error(err))
			*warned = true
		}
		return false
	}
	*warned = false
	return true
}

// addWatch watches fs.URI and remembers the file it points at, so a chmod of that same file can be told apart
// from a replacement. The stat runs before Add: if the path is swapped in between, watched is the older file, so
// a later chmod resyncs instead of being skipped. watched stays nil if the stat fails, which makes a chmod resync.
func (fs *Sync) addWatch() error {
	info := fs.statURI()
	if err := fs.watcher.Add(fs.URI); err != nil {
		return err
	}
	fs.watched = info
	return nil
}

// statURI stats fs.URI and returns nil if that fails
func (fs *Sync) statURI() os.FileInfo {
	info, err := os.Stat(fs.URI)
	if err != nil {
		return nil
	}
	// on windows the file ID is read lazily from the path on the first SameFile call; load it now, while the
	// path still points at the file being watched
	os.SameFile(info, info)
	return info
}

// reAddWatcher retries watcher.Add with backoff; returns the last Add error, or ctx.Err() if cancelled
func (fs *Sync) reAddWatcher(ctx context.Context) error {
	var err error
	for attempt := 0; attempt < reAddMaxAttempts; attempt++ {
		if err = fs.addWatch(); err == nil {
			return nil
		}
		if attempt == reAddMaxAttempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(reAddBackoff):
		}
	}
	return err
}

func (fs *Sync) sendDataSync(ctx context.Context, dataSync chan<- sync.DataSync) {
	fs.Logger.Debug(fmt.Sprintf("Data sync received for %s", fs.URI))

	msg := defaultState
	fetched := false
	m, err := fs.fetch(ctx)
	switch {
	case err != nil:
		fs.Logger.Error(fmt.Sprintf("Error fetching %s: %s", fs.URI, err.Error()))
	case m == "":
		fs.Logger.Warn(fmt.Sprintf("file %s is empty", fs.URI))
	default:
		msg = m
		fetched = true
	}
	dataSync <- sync.DataSync{FlagData: msg, Source: fs.URI}
	// only count a real payload, not the empty/error fallback to defaultState
	if fetched {
		fs.SyncMetricsRecorder.RecordFlagConfigReceived(ctx, syncmetrics.SourceFile, fs.URI, "")
	}
}

func (fs *Sync) fetch(_ context.Context) (string, error) {
	if fs.URI == "" {
		return "", errors.New("no filepath string set")
	}

	file, err := os.Open(fs.URI)
	if err != nil {
		return "", fmt.Errorf("error opening file %s: %w", fs.URI, err)
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return "", fmt.Errorf("error reading file %s: %w", fs.URI, err)
	}

	// File extension is used to determine the content type, so media type is unnecessary
	json, err := utils.ConvertToJSON(data, filepath.Ext(fs.URI), "")
	if err != nil {
		return "", fmt.Errorf("error converting file content to json: %w", err)
	}
	return json, nil
}
