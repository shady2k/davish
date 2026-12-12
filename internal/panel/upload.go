package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
)

const (
	maxUploadSize = 1 << 30
	transferChunk = 32 << 10
)

// FilesUpload transfers exactly size bytes through the launcher's upload
// stream. The launcher commits only at finish, under its own effect policy.
func (b *Bridge) FilesUpload(ctx context.Context, name string, size int64, body io.Reader, progress func(int64)) error {
	if err := checkPath(name); err != nil {
		return err
	}
	if size < 0 || size > maxUploadSize {
		return Failure("limit_exceeded")
	}
	stream, err := b.ackUpload(ctx, bridgeRequest{
		Op: "stream.open", Kind: "file.upload", Args: struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		}{name, size},
	}, 0)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = b.send(context.WithoutCancel(ctx), bridgeRequest{Op: "stream.cancel", ID: stream})
		}
	}()
	buf := make([]byte, transferChunk)
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		chunk := buf[:min(int64(len(buf)), size-offset)]
		if _, err := io.ReadFull(body, chunk); err != nil {
			return err
		}
		offset += int64(len(chunk))
		_, err := b.ackUpload(ctx, bridgeRequest{Op: "stream.write", Args: struct {
			Stream uint32 `json:"stream"`
			Data   []byte `json:"data"`
		}{stream, chunk}}, offset)
		if err != nil {
			return err
		}
		if progress != nil {
			progress(offset)
		}
	}
	if _, err := io.ReadFull(body, buf[:1]); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("upload exceeds its declared size")
	}
	_, err = b.ackUpload(ctx, bridgeRequest{Op: "stream.finish", Args: struct {
		Stream uint32 `json:"stream"`
	}{stream}}, size)
	committed = err == nil
	return err
}

func (b *Bridge) ackUpload(ctx context.Context, req bridgeRequest, expected int64) (uint32, error) {
	frame, err := b.exchange(ctx, req)
	if err != nil {
		return 0, err
	}
	var reply struct {
		Op       string  `json:"op"`
		ID       uint32  `json:"id"`
		Accepted *int64  `json:"accepted"`
		Error    Failure `json:"error"`
	}
	if json.Unmarshal(frame, &reply) != nil || reply.Op != req.Op ||
		(reply.Error != "") == (reply.Accepted != nil) {
		return 0, errors.New("invalid upload reply")
	}
	if reply.Error != "" {
		return 0, reply.Error
	}
	if *reply.Accepted != expected {
		return 0, errors.New("upload acknowledgement does not match bytes sent")
	}
	return reply.ID, nil
}
