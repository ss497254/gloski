package master

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/proto/agentv1"
)

// copyFile sends one regular file, directly when the devices can reach each
// other and through the master otherwise.
func (r *fileOpRunner) copyFile(ctx context.Context, step copyStep, dst string) error {
	meta := &agentv1.FileMeta{Mode: uint32(step.mode), ModTimeUnixNano: step.modTime.UnixNano()}
	base := r.bytesDone
	progress := func(written int64) {
		r.op.update(false, func(view *fileOpView) { view.BytesDone = base + written })
	}
	r.op.update(false, func(view *fileOpView) { view.Current = step.src })

	var written int64
	var err error
	sent := false
	if r.direct {
		var fallback fallbackKind
		var reason string
		written, fallback, reason, err = r.directFile(ctx, step.src, dst, meta, progress)
		switch fallback {
		case noFallback:
			sent = true
		case fallbackAll:
			r.direct = false
			r.op.update(true, func(view *fileOpView) { view.Path, view.PathReason = fileOpMaster, reason })
			slog.InfoContext(ctx, "direct transfer unavailable, using the master", "source_device", r.source, "target_device", r.target, "reason", reason, logger.KeyCode, errcode.PeerUnreachable)
		case fallbackFile:
			slog.InfoContext(ctx, "direct transfer failed for one file, using the master", "path", step.src, "reason", reason)
		}
	}
	if !sent {
		progress(0)
		written, err = r.masterFile(ctx, step.src, dst, meta, progress)
	}
	if err != nil {
		r.bytesDone = base
		r.op.update(false, func(view *fileOpView) { view.BytesDone = base })
		return err
	}
	r.bytesDone = base + written
	r.filesDone++
	done := r.filesDone
	r.op.update(false, func(view *fileOpView) { view.BytesDone, view.FilesDone = base+written, done })
	return nil
}

type fallbackKind int

const (
	noFallback   fallbackKind = iota
	fallbackFile              // this file goes through the master
	fallbackAll               // the devices cannot reach each other: the rest too
)

// directFile asks the source to serve the file and the target to pull it.
// When the target reaches no address, nothing was written and the caller
// falls back to the master path.
func (r *fileOpRunner) directFile(ctx context.Context, src, dst string, meta *agentv1.FileMeta, progress func(int64)) (int64, fallbackKind, string, error) {
	id := uuid.NewString()
	served, err := r.agents.ServeTransfer(ctx, r.source, &agentv1.ServeTransfer{
		TransferId: id, Path: src, IdleTimeoutSec: int32(r.idle / time.Second),
	})
	if err != nil {
		if stopping(ctx, err) != nil {
			return 0, noFallback, "", err
		}
		return 0, fallbackFile, "the source device could not serve the file directly: " + err.Error(), err
	}
	port := strconv.Itoa(int(served.GetPort()))
	addresses := make([]string, 0, len(served.GetAddresses()))
	for _, ip := range served.GetAddresses() {
		addresses = append(addresses, net.JoinHostPort(ip, port))
	}
	result, err := r.agents.PullTransfer(ctx, r.target, &agentv1.PullTransfer{
		TransferId: id, Addresses: addresses, Path: dst, Meta: meta,
		DialTimeoutMs: int32(r.dialTimeout / time.Millisecond),
	}, progress)
	if err != nil || result.GetError() != "" {
		// Close the source's listener now rather than at its idle timeout;
		// on a cancel this is also what breaks the target's read.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		r.agents.StopServeTransfer(stopCtx, r.source, id)
		cancel()
	}
	if err != nil {
		return 0, noFallback, "", err
	}
	if message := result.GetError(); message != "" {
		if result.GetNotStarted() && result.GetAddress() == "" {
			reason := "the target device could not reach the source device directly: " + message
			return 0, fallbackAll, reason, errcode.New(errcode.PeerUnreachable, reason)
		}
		if result.GetNotStarted() {
			// Connected, but broke before the first byte: retry this file
			// through the master, keep the direct path for the rest.
			return 0, fallbackFile, "the direct transfer broke before any data arrived: " + message, &agentstream.RemoteError{Message: message}
		}
		return result.GetBytes(), noFallback, "", &agentstream.RemoteError{Message: message}
	}
	return result.GetBytes(), noFallback, "", nil
}

// masterFile joins a download from the source to an upload to the target
// inside the master. The pipes are unbuffered, so the slower device sets the
// pace and memory use stays flat whatever the file size.
func (r *fileOpRunner) masterFile(ctx context.Context, src, dst string, meta *agentv1.FileMeta, progress func(int64)) (int64, error) {
	down, err := r.devices.startDownload(ctx, r.source, src, 0, 0)
	if err != nil {
		return 0, err
	}
	up, err := r.devices.beginTransfer(ctx, r.target, &agentv1.FileTransfer{
		Direction: agentv1.FileTransferDirection_FILE_TRANSFER_DIRECTION_UPLOAD,
		Path:      dst,
		Meta:      meta,
	})
	if err != nil {
		_ = down.reader.CloseWithError(err)
		return 0, err
	}

	abort := func(cause error) {
		_ = down.reader.CloseWithError(cause)
		_ = up.writer.CloseWithError(cause)
	}
	stalled := errcode.New(errcode.TransferTimeout, fmt.Sprintf("no data moved for %s", r.idle))
	watchdog := time.AfterFunc(r.idle, func() { abort(stalled) })
	defer watchdog.Stop()
	writer := &progressWriter{writer: up.writer, onWrite: func(total int64) {
		watchdog.Reset(r.idle)
		progress(total)
	}}

	copied := make(chan error, 1)
	go routine.SafeWrap(func() {
		copyErr := errors.New("copy stopped unexpectedly")
		defer func() { copied <- copyErr }()
		_, copyErr = io.Copy(writer, down.reader)
		// nil closes normally: the target sees the end of the file.
		_ = up.writer.CloseWithError(copyErr)
		if copyErr != nil {
			// Unblock the source, which may still be sending.
			_ = down.reader.CloseWithError(copyErr)
		}
	})

	var copyErr error
	select {
	case copyErr = <-copied:
	case <-ctx.Done():
		abort(ctx.Err())
		<-copied
		return writer.total, ctx.Err()
	}
	watchdog.Stop()

	upErr := waitTransfer(ctx, up)
	downErr := waitTransfer(ctx, down)
	switch {
	case ctx.Err() != nil:
		return writer.total, ctx.Err()
	case downErr != nil:
		return writer.total, fmt.Errorf("reading on the source device: %w", downErr)
	case upErr != nil:
		return writer.total, fmt.Errorf("writing on the target device: %w", upErr)
	case copyErr != nil:
		return writer.total, copyErr
	}
	return writer.total, nil
}

// waitTransfer waits for a device's result for one transfer, or ctx.
func waitTransfer(ctx context.Context, tr *transfer) error {
	select {
	case <-tr.done:
		return tr.wait()
	case <-ctx.Done():
		return ctx.Err()
	}
}

type progressWriter struct {
	writer  io.Writer
	total   int64
	onWrite func(int64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.total += int64(n)
	if n > 0 && w.onWrite != nil {
		w.onWrite(w.total)
	}
	return n, err
}
