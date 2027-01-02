package postread

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"

	"backend/internal/db/sqlc"
)

// Labels reads the moderation label of each hidden item of author, by post or
// reply ID (MOD-PST-006). Call it only to answer the author: the label and the
// hidden words are theirs alone.
func Labels(
	ctx context.Context, q sqlc.Querier, author pgtype.UUID,
	ids []string, types ...common.ModerationTargetType,
) (map[string]*common.ModerationLabel, error) {
	labels := map[string]*common.ModerationLabel{}
	if len(ids) == 0 {
		return labels, nil
	}
	names := make([]string, len(types))
	for index, targetType := range types {
		names[index] = string(targetType)
	}
	rows, err := q.GetModerationLabels(ctx, sqlc.GetModerationLabelsParams{
		TargetTypes: names, TargetKeys: ids, OwnerDid: author,
	})
	if err != nil {
		return nil, fmt.Errorf("read moderation labels: %w", err)
	}
	for _, row := range rows {
		label := &common.ModerationLabel{
			ReasonCode: common.ModerationReasonCode(row.ReasonCode.String),
			DecidedAt:  row.DecidedAt.Time.UTC(),
		}
		if row.AuthorText.Valid {
			text := common.ModerationAuthorText(row.AuthorText.String)
			label.AuthorText = &text
		}
		labels[row.TargetKey] = label
	}
	return labels, nil
}
