package panel

import (
	"context"
	"encoding/json"
	"strings"

	"davish/internal/apperr"
	"davish/internal/conn"
	"davish/internal/logs"
)

func historyBindings(source conn.TransportSource, host string) map[string]binding {
	searcher := logs.NewSearcherWithTransport(source)
	return map[string]binding{
		"LogsSearch": {2, func(ctx context.Context, args []json.RawMessage) (any, error) {
			var source logs.Source
			var query logs.SearchQuery
			if !decodeFrame(args[0], &source, "kind", "target") ||
				!decodeFrame(args[1], &query, "query", "matchCase") ||
				!validLogTarget(source.Target) || len(query.Query) > 4096 {
				return nil, apperr.New(apperr.InvalidInput, "invalid history search")
			}
			return searcher.Search(ctx, host, source, query, "")
		}},
		"LogsAround": {1, func(ctx context.Context, args []json.RawMessage) (any, error) {
			var page conn.LogsAround
			if !decodeFrame(args[0], &page, "path", "from", "count") ||
				!validLogTarget(page.Path) || page.From > 1<<31-logs.AroundLimit {
				return nil, apperr.New(apperr.InvalidInput, "invalid history page")
			}
			return searcher.Around(ctx, host, page.Path, page.From, page.Count)
		}},
	}
}

func validLogTarget(target string) bool {
	return len(target) <= 4096 && !strings.ContainsAny(target, "\x00\r\n")
}
