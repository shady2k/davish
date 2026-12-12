package panel

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// FilesDownload reserves the selected file with the launcher. The resulting
// ticket can only be redeemed through the parent window's download workflow.
func (b *Bridge) FilesDownload(ctx context.Context, name string) (string, error) {
	if err := checkPath(name); err != nil {
		return "", err
	}
	frame, err := b.exchange(ctx, bridgeRequest{
		Op: "stream.open", Kind: "file.download", Args: filePath{name},
	})
	if err != nil {
		return "", err
	}
	var reply bridgeReply
	if json.Unmarshal(frame, &reply) != nil || reply.Op != "stream.open" ||
		(reply.Error != "") == (reply.Value != nil) {
		return "", errors.New("invalid download reply")
	}
	if reply.Error != "" {
		return "", reply.Error
	}
	var value struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal(reply.Value, &value); err != nil {
		return "", err
	}
	decoded, err := hex.DecodeString(value.Ticket)
	if err != nil || len(decoded) != 32 || hex.EncodeToString(decoded) != value.Ticket {
		return "", errors.New("invalid download ticket")
	}
	return value.Ticket, nil
}
