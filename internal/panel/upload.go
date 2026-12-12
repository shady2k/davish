package panel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"time"

	"davish/internal/apperr"
	"davish/internal/conn"
)

const (
	uploadChunk = 32 << 10
	uploadLimit = 1 << 30
)

func mountUpload(p *panel, source conn.TransportSource) {
	if p.streams == nil {
		p.streams = make(map[string]http.HandlerFunc)
	}
	p.streams["FilesUpload"] = func(w http.ResponseWriter, r *http.Request) {
		uploadFile(w, r, source)
	}
}

type uploadUpdate struct {
	Accepted *int64        `json:"accepted,omitempty"`
	Done     bool          `json:"done,omitempty"`
	Error    *apperr.Error `json:"error,omitempty"`
}

func uploadFile(w http.ResponseWriter, r *http.Request, source conn.TransportSource) {
	if source == nil {
		writeJSON(w, http.StatusServiceUnavailable, apperr.Format(bindingError(conn.ErrUnsupported)))
		return
	}
	transport, supported := source.Transport(panelHostID).(conn.FileUploader)
	if !supported {
		writeJSON(w, http.StatusServiceUnavailable, apperr.Format(bindingError(conn.ErrUnsupported)))
		return
	}
	controller := http.NewResponseController(w)
	const stallTimeout = 30 * time.Second
	_ = controller.SetReadDeadline(time.Now().Add(stallTimeout))
	r.Body = http.MaxBytesReader(w, r.Body, uploadLimit+(32<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		uploadBadInput(w)
		return
	}
	readField := func(name string, limit int64) (string, bool) {
		part, err := reader.NextPart()
		if err != nil || part.FormName() != name || part.FileName() != "" {
			return "", false
		}
		data, err := io.ReadAll(io.LimitReader(part, limit+1))
		return string(data), err == nil && int64(len(data)) <= limit
	}
	path, ok := readField("path", 4*4096)
	if !ok || !validTransferPath(path) {
		uploadBadInput(w)
		return
	}
	rawSize, ok := readField("size", 20)
	size, err := strconv.ParseInt(rawSize, 10, 64)
	if !ok || err != nil || size < 0 {
		uploadBadInput(w)
		return
	}
	if size > uploadLimit {
		writeJSON(w, http.StatusRequestEntityTooLarge, apperr.New(apperr.FSTooLarge, ""))
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		uploadBadInput(w)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	_ = controller.EnableFullDuplex()
	w.Header().Set("Content-Type", "application/x-ndjson")
	encode := json.NewEncoder(w)
	send := func(update uploadUpdate) {
		_ = controller.SetWriteDeadline(time.Now().Add(stallTimeout))
		if encode.Encode(update) != nil || controller.Flush() != nil {
			cancel()
		}
	}
	// A deadline covers receiving the next chunk, while the bridge bounds
	// ordinary host requests and gives approval its own time budget.
	body := &uploadPart{
		body: part, boundary: reader.NextPart, remainder: r.Body,
		beforeRead: func() { _ = controller.SetReadDeadline(time.Now().Add(stallTimeout)) },
	}
	err = transport.UploadFile(ctx, path, size, body, func(n int64) {
		send(uploadUpdate{Accepted: &n})
	})
	if err != nil {
		var named *apperr.Error
		if !errors.As(bindingError(err), &named) {
			named = apperr.New(apperr.CmdFailed, "")
		}
		send(uploadUpdate{Error: named})
		return
	}
	send(uploadUpdate{Done: true})
}

// Check the multipart terminator before returning EOF, which grants the
// upload permission to request commit.
type uploadPart struct {
	body       io.Reader
	boundary   func() (*multipart.Part, error)
	remainder  io.Reader
	beforeRead func()
}

func (p *uploadPart) Read(data []byte) (int, error) {
	p.beforeRead()
	n, err := p.body.Read(data)
	if err == io.EOF {
		if _, end := p.boundary(); !errors.Is(end, io.EOF) {
			return n, apperr.New(apperr.InvalidInput, "")
		}
		if _, drainErr := io.Copy(io.Discard, p.remainder); drainErr != nil {
			return n, drainErr
		}
	}
	return n, err
}

func uploadBadInput(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, apperr.New(apperr.InvalidInput, ""))
}

func (b *bridge) UploadFile(ctx context.Context, path string, size int64, body io.Reader, progress func(int64)) error {
	var stream uint32
	err := b.request(ctx, finiteRequest{
		Op: "stream.open", Kind: "file.upload", Args: struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		}{path, size},
	}, func(frame []byte, id uint32) error {
		stream = id
		return decodeUploadReply(frame, id, "stream.open", 0)
	})
	if stream != 0 {
		defer b.sendCancel(stream)
	}
	if err != nil {
		return err
	}

	buf := make([]byte, uploadChunk)
	var accepted int64
	for {
		n, readErr := body.Read(buf)
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		if n > 0 {
			next := accepted + int64(n)
			if next > size {
				return apperr.New(apperr.InvalidInput, "")
			}
			err = b.request(ctx, finiteRequest{Op: "stream.write", Args: struct {
				Stream uint32 `json:"stream"`
				Data   []byte `json:"data"`
			}{stream, buf[:n]}}, func(frame []byte, id uint32) error {
				return decodeUploadReply(frame, id, "stream.write", next)
			})
			if err != nil {
				return err
			}
			accepted = next
			progress(accepted)
		}
		if readErr == io.EOF {
			break
		}
	}
	if accepted != size {
		return apperr.New(apperr.InvalidInput, "")
	}
	return b.request(ctx, finiteRequest{Op: "stream.finish", Args: struct {
		Stream uint32 `json:"stream"`
	}{stream}}, func(frame []byte, id uint32) error {
		return decodeUploadReply(frame, id, "stream.finish", size)
	})
}

func decodeUploadReply(frame []byte, id uint32, op string, accepted int64) error {
	var header struct {
		Op       string `json:"op"`
		ID       uint32 `json:"id"`
		Accepted int64  `json:"accepted"`
		Error    string `json:"error"`
	}
	if decodeFrame(frame, &header, "op", "id", "accepted") &&
		header.Op == op && header.ID == id && header.Accepted == accepted {
		return nil
	}
	if decodeFrame(frame, &header, "op", "id", "error") && header.ID == id &&
		(header.Op == op || (op == "stream.open" && header.Op == "stream.end")) {
		if header.Error == "already_exists" || header.Error == "version_conflict" {
			return apperr.New(apperr.FSChanged, "")
		}
		if header.Error == "permission_denied" {
			return apperr.New(apperr.FSPermissionDenied, "")
		}
		if err := operationError(header.Error); err != nil {
			return err
		}
	}
	return apperr.New(apperr.CmdFailed, "invalid file upload reply")
}
