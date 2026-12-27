//go:build integration

package memory

import "context"

// IndexConversationForTest runs one incremental indexing step without background retries.
func IndexConversationForTest(ctx context.Context, s *Service, c Conversation, after Watermark) (Watermark, error) {
	return s.indexConversation(ctx, s.snapshot(), c, after)
}
