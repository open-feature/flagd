package service

import (
	"context"
	"testing"

	syncv12 "buf.build/gen/go/open-feature/flagd/protocolbuffers/go/flagd/sync/v1"
	syncv1 "buf.build/gen/go/open-feature/flagd/protocolbuffers/go/sync/v1"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/flagd-proxy/pkg/service/subscriptions"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// doneStream is a server stream whose context is already done, so a handler that accepts the request returns
// right away instead of streaming.
type doneStream[Res any] struct {
	grpc.ServerStream
	ctx context.Context
}

func (s doneStream[Res]) Context() context.Context { return s.ctx }

func (s doneStream[Res]) Send(*Res) error { return nil }

func TestHandlersRejectInvalidSelectors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := logger.NewLogger(nil, false)
	store := subscriptions.NewManager(ctx, log)
	h := &handler{syncStore: store, logger: log, ctx: ctx}
	oldH := &oldHandler{syncStore: store, logger: log, ctx: ctx}

	streamCtx, cancelStream := context.WithCancel(context.Background())
	cancelStream()

	for _, selector := range []string{
		"file:/etc/passwd",
		"https://example.com/flags.json",
		"core.openfeature.dev/ns",
		"core.openfeature.dev/../flags",
		"core.openfeature.dev/ns/..",
	} {
		calls := map[string]func() error{
			"SyncFlags": func() error {
				return h.SyncFlags(
					&syncv12.SyncFlagsRequest{Selector: selector},
					doneStream[syncv12.SyncFlagsResponse]{ctx: streamCtx},
				)
			},
			"FetchAllFlags": func() error {
				_, err := h.FetchAllFlags(ctx, &syncv12.FetchAllFlagsRequest{Selector: selector})
				return err
			},
			"deprecated SyncFlags": func() error {
				return oldH.SyncFlags(
					&syncv1.SyncFlagsRequest{Selector: selector},
					doneStream[syncv1.SyncFlagsResponse]{ctx: streamCtx},
				)
			},
			"deprecated FetchAllFlags": func() error {
				_, err := oldH.FetchAllFlags(ctx, &syncv1.FetchAllFlagsRequest{Selector: selector})
				return err
			},
		}
		for name, call := range calls {
			t.Run(name+" "+selector, func(t *testing.T) {
				err := call()
				if status.Code(err) != codes.InvalidArgument {
					t.Errorf("expected an InvalidArgument error, got %v", err)
				}
			})
		}
	}
}
