package file

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/google/go-cmp/cmp"
)

func Test_fileInfoWatcher_Close(t *testing.T) {
	tests := []struct {
		name    string
		watcher *fileInfoWatcher
		wantErr bool
	}{
		{
			name:    "all chans close",
			watcher: makeTestWatcher(t, map[string]fs.FileInfo{}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.watcher.Close(); (err != nil) != tt.wantErr {
				t.Errorf("fileInfoWatcher.Close() error = %v, wantErr %v", err, tt.wantErr)
			}
			if _, ok := (<-tt.watcher.Errors()); ok != false {
				t.Error("fileInfoWatcher.Close() failed to close error chan")
			}
			if _, ok := (<-tt.watcher.Events()); ok != false {
				t.Error("fileInfoWatcher.Close() failed to close events chan")
			}
		})
	}
}

// Test_fileInfoWatcher_Close_racesWithTimer ensures Close does not panic with
// "send on closed channel" when the timer goroutine is actively emitting events.
// Close must stop that goroutine before closing the channels it sends on.
func Test_fileInfoWatcher_Close_racesWithTimer(t *testing.T) {
	watcher := makeTestWatcher(t, map[string]fs.FileInfo{
		"foo": &mockFileInfo{name: "foo", modTime: time.Now()},
	})
	// an unbuffered event chan with no reader forces the timer goroutine to block
	// mid-send, which is exactly when the unguarded Close() panicked
	watcher.evChan = make(chan fsnotify.Event)
	statCalled := make(chan struct{})
	var statOnce sync.Once
	// every stat reports a newer modtime, so update() emits a Write event and
	// blocks on the send; statCalled signals the goroutine has reached update()
	watcher.statFunc = func(_ string) (fs.FileInfo, error) {
		statOnce.Do(func() { close(statCalled) })
		return &mockFileInfo{name: "foo", modTime: time.Now().Add(time.Hour)}, nil
	}

	watcher.run(context.Background(), time.Millisecond)
	<-statCalled

	if err := watcher.Close(); err != nil {
		t.Errorf("fileInfoWatcher.Close() error = %v", err)
	}
	// Close is idempotent: a second call must not panic on a re-closed channel
	if err := watcher.Close(); err != nil {
		t.Errorf("second fileInfoWatcher.Close() error = %v", err)
	}

	for range watcher.Events() {
	    // Close must have stopped the timer goroutine and closed both channels;
	    // draining the (buffered) events chan blocks forever unless it is closed
	}
	if _, ok := <-watcher.Errors(); ok {
		t.Error("fileInfoWatcher.Close() failed to close error chan")
	}
}

func Test_fileInfoWatcher_Add(t *testing.T) {
	tests := []struct {
		name    string
		watcher *fileInfoWatcher
		add     []string
		want    map[string]fs.FileInfo
		wantErr bool
	}{
		{
			name:    "add one watch",
			watcher: makeTestWatcher(t, map[string]fs.FileInfo{}),
			add:     []string{"/foo"},
			want: map[string]fs.FileInfo{
				"/foo": &mockFileInfo{},
			},
		},
	}
	for _, tt := range tests {
		tt.watcher.statFunc = makeStatFunc(t, &mockFileInfo{})
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range tt.add {
				if err := tt.watcher.Add(path); (err != nil) != tt.wantErr {
					t.Errorf("fileInfoWatcher.Add() error = %v, wantErr %v", err, tt.wantErr)
				}
			}
			if !cmp.Equal(tt.watcher.watches, tt.want, cmp.AllowUnexported(mockFileInfo{})) {
				t.Errorf("fileInfoWatcher.Add(): want-, got+: %v ", cmp.Diff(tt.want, tt.watcher.watches))
			}
		})
	}
}

func Test_fileInfoWatcher_Remove(t *testing.T) {
	tests := []struct {
		name       string
		watcher    *fileInfoWatcher
		removeThis string
		want       []string
	}{{
		name:       "remove foo",
		watcher:    makeTestWatcher(t, map[string]fs.FileInfo{"foo": &mockFileInfo{}, "bar": &mockFileInfo{}}),
		removeThis: "foo",
		want:       []string{"bar"},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.watcher.Remove(tt.removeThis)
			if err != nil {
				t.Errorf("fileInfoWatcher.Remove() error = %v", err)
			}
			if !cmp.Equal(tt.watcher.WatchList(), tt.want) {
				t.Errorf("fileInfoWatcher.Add(): want-, got+: %v ", cmp.Diff(tt.want, tt.watcher.WatchList()))
			}
		})
	}
}

func Test_fileInfoWatcher_update(t *testing.T) {
	tests := []struct {
		name     string
		watcher  *fileInfoWatcher
		statFunc func(string) (fs.FileInfo, error)
		wantErr  bool
		want     *fsnotify.Event
	}{
		{
			name: "chmod",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name: "foo",
						mode: 0,
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return &mockFileInfo{
					name: "foo",
					mode: 1,
				}, nil
			},
			want: &fsnotify.Event{Name: "foo", Op: fsnotify.Chmod},
		},
		{
			name: "write",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name:    "foo",
						modTime: time.Now().Local(),
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return &mockFileInfo{
					name:    "foo",
					modTime: (time.Now().Local().Add(5 * time.Minute)),
				}, nil
			},
			want: &fsnotify.Event{Name: "foo", Op: fsnotify.Write},
		},
		{
			name: "write with older mod time",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name:    "foo",
						modTime: time.Unix(2, 0),
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return &mockFileInfo{
					name:    "foo",
					modTime: time.Unix(1, 0),
				}, nil
			},
			want: &fsnotify.Event{Name: "foo", Op: fsnotify.Write},
		},
		{
			name: "write with same mod time and different size",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name:    "foo",
						size:    1,
						modTime: time.Unix(1, 0),
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return &mockFileInfo{
					name:    "foo",
					size:    2,
					modTime: time.Unix(1, 0),
				}, nil
			},
			want: &fsnotify.Event{Name: "foo", Op: fsnotify.Write},
		},
		{
			name: "remove",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name: "foo",
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return nil, fmt.Errorf("mock file-no-existy error: %w", os.ErrNotExist)
			},
			want: &fsnotify.Event{Name: "foo", Op: fsnotify.Remove},
		},
		{
			name: "unknown error",
			watcher: makeTestWatcher(t,
				map[string]fs.FileInfo{
					"foo": &mockFileInfo{
						name: "foo",
					},
				},
			),
			statFunc: func(_ string) (fs.FileInfo, error) {
				return nil, errors.New("unhandled error")
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// set the statFunc
			tt.watcher.statFunc = tt.statFunc
			// run an update
			// this also flexes fileinfowatcher.generateEvent()
			err := tt.watcher.update()
			if err != nil {
				if tt.wantErr {
					return
				}
				t.Errorf("fileInfoWatcher.update() unexpected error = %v, wantErr %v", err, tt.wantErr)
			}
			// slurp an event off the event chan
			out := <-tt.watcher.Events()
			if out != *tt.want {
				t.Errorf("fileInfoWatcher.update() wanted %v, got %v", tt.want, out)
			}
		})
	}
}

// Helpers

// makeTestWatcher returns a pointer to a fileInfoWatcher suitable for testing
func makeTestWatcher(t *testing.T, watches map[string]fs.FileInfo) *fileInfoWatcher {
	t.Helper()

	return &fileInfoWatcher{
		evChan:  make(chan fsnotify.Event, 512),
		erChan:  make(chan error, 512),
		watches: watches,
		done:    make(chan struct{}),
	}
}

// makeStateFunc returns an os.Stat wrapper that parrots back whatever its
// constructor is given
func makeStatFunc(t *testing.T, fi fs.FileInfo) func(string) (fs.FileInfo, error) {
	t.Helper()
	return func(_ string) (fs.FileInfo, error) {
		return fi, nil
	}
}

// mockFileInfo implements fs.FileInfo for mocks
type mockFileInfo struct {
	name    string      // base name of the file
	size    int64       // length in bytes for regular files; system-dependent for others
	mode    fs.FileMode // file mode bits
	modTime time.Time   // modification time
}

// explicitly impements fs.FileInfo
var _ fs.FileInfo = &mockFileInfo{}

func (mfi *mockFileInfo) Name() string {
	return mfi.name
}

func (mfi *mockFileInfo) Size() int64 {
	return mfi.size
}

func (mfi *mockFileInfo) Mode() fs.FileMode {
	return mfi.mode
}

func (mfi *mockFileInfo) ModTime() time.Time {
	return mfi.modTime
}

func (mfi *mockFileInfo) IsDir() bool {
	return false
}

func (mfi *mockFileInfo) Sys() any {
	return "foo"
}
