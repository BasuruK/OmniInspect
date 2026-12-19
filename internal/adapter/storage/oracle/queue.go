package oracle

import (
	"OmniView/internal/core/domain"
	"context"
	"fmt"
)

// CheckQueueDepth checks the queue depth for the given subscriber ID
func (oa *OracleAdapter) CheckQueueDepth(ctx context.Context, subscriberID string, queueTableName string) (int, error) {
	query := fmt.Sprintf(`SELECT COUNT(*) 
			  FROM %s
			  WHERE QUEUE = :queueName
			  AND CONSUMER_NAME = :subscriberID
			  AND MSG_STATE = 'READY'`, queueTableName)

	results, err := oa.FetchWithParams(ctx, query, map[string]interface{}{
		"queueName":    domain.QueueName,
		"subscriberID": subscriberID,
	})
	if err != nil {
		return 0, err
	}
	if len(results) == 0 {
		return 0, fmt.Errorf("no results returned from queue depth query")
	}

	count, err := parseCountResult(results)
	if err != nil {
		return 0, fmt.Errorf("failed to parse count result: %v", err)
	}

	return count, nil
}
