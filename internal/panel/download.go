package panel

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"davish/internal/apperr"
	"davish/internal/conn"
)

var downloadTicketPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type preparedDownload struct {
	Ticket string `json:"ticket"`
}

func (p *preparedDownload) UnmarshalJSON(data []byte) error {
	type reply preparedDownload
	if !decodeFrame(data, (*reply)(p), "ticket") || !downloadTicketPattern.MatchString(p.Ticket) {
		return apperr.New(apperr.Internal, "invalid download ticket from the panel bridge")
	}
	return nil
}

func mountDownload(p *panel, source conn.TransportSource) {
	p.bindings["FilesDownload"] = binding{1, func(ctx context.Context, raw []json.RawMessage) (any, error) {
		var path string
		if json.Unmarshal(raw[0], &path) != nil || !validTransferPath(path) {
			return nil, apperr.New(apperr.InvalidInput, "invalid panel download path")
		}
		if source == nil {
			return nil, conn.ErrUnsupported
		}
		transport, ok := source.Transport(panelHostID).(conn.DownloadPreparer)
		if !ok {
			return nil, conn.ErrUnsupported
		}
		ticket, err := transport.PrepareDownload(ctx, path)
		return preparedDownload{Ticket: ticket}, err
	}}
}

func (b *bridge) PrepareDownload(ctx context.Context, path string) (string, error) {
	result, err := fileReplyOf[preparedDownload](ctx, b, finiteRequest{
		Op: "stream.open", Kind: "file.download", Args: filePath{Path: path},
	})
	return result.Ticket, err
}

func validTransferPath(path string) bool {
	return strings.HasPrefix(path, "/") &&
		utf8.RuneCountInString(path) <= 4096 && !strings.ContainsRune(path, 0)
}
