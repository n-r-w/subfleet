//go:build !integration

package execution

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

// TestIndependentManagedFlush checks that an unrelated command can reach its pump during a blocked flush.
func TestIndependentManagedFlush(t *testing.T) {
	t.Parallel()
	// Arrange two installed generations and hold the first pump before its writer decision.
	s := New(nil, nil, nil, nil, nil, nil, nil)
	var first, second chatActor
	first.epoch, second.epoch = 1, 1
	first.barriers, second.barriers = make(chan (<-chan error)), make(chan (<-chan error))
	s.managed.handles = map[string]*chatActor{"first": &first, "second": &second}
	flush := func(owner string) <-chan error {
		result := make(chan error, 1)
		go func() {
			result <- s.FlushManagedOutput(t.Context(), delegation.ManagedBinding{
				Owner:             owner,
				Epoch:             1,
				AutomaticDelivery: false,
			})
		}()
		return result
	}
	held := make(chan error)
	done := flush("first")
	first.barriers <- held
	defer close(held)

	// Act by requesting the second flush without releasing the first one.
	other := flush("second")
	ready := make(chan error)
	close(ready)
	select {
	case second.barriers <- ready:
	case <-time.After(time.Second):
		t.Fatal("second pump could not receive its command")
	}
	// Assert the second pump completes independently.
	require.NoError(t, <-other)
	require.Empty(t, done)
}

// TestThinkingNormalization verifies streaming and snapshot thinking normalization across chunk boundaries.
func TestThinkingNormalization(t *testing.T) {
	t.Parallel()

	// Arrange chunks with leading/trailing blank lines, multi-chunk newline bursts, and preserved indentation.
	chunks := []string{
		"  \n\n\t",
		"First",
		" line ",
		"end   \r\n",
		"   \n",
		"\n\n",
		"  indented",
		"\nnext\n\n   ",
	}

	// Act by streaming chunks through thinkingStream and normalizing the joined text as a snapshot.
	var stream thinkingStream
	var streamed strings.Builder
	for _, chunk := range chunks {
		streamed.WriteString(stream.push(chunk, false))
	}
	snapshot := normalizeThinking(strings.Join(chunks, ""))

	// Assert both streaming and snapshot normalization yield identical clean output.
	want := "First line end\n\n  indented\nnext"
	require.Equal(t, want, streamed.String())
	require.Equal(t, want, snapshot)
	require.Empty(t, normalizeThinking("  \n\r\n\t  "))
}

// TestThinkingEmphasis compares a snapshot with streams cut inside any delimiter or word.
func TestThinkingEmphasis(t *testing.T) {
	t.Parallel()
	// Arrange prose, nested emphasis, and characters that have a literal meaning in developer text.
	for _, tc := range []struct{ input, want string }{
		{"**Refining GetTask counts**\r\n*next* _step_ __now__", "Refining GetTask counts\nnext step now"},
		{"***Check***: ___файл___ (**one**), _two_.", "Check: файл (one), two."},
		{"**Use *this* and _that_**", "Use this and that"},
		{"**Check *ptr and **/*.go**", "Check *ptr and **/*.go"},
		{"Search *test*.go and *test*.", "Search *test*.go and test."},
		{`if __name__ == "__main__":`, `if __name__ == "__main__":`},
		{"“_check_” **Inspect src/** – **done**…", "“check” Inspect src/ – done…"},
		{"`` **literal** `x` `` *after*", "`` **literal** `x` `` after"},
		{"**Результат**: _готово_!", "Результат: готово!"},
		{"**Inspect** \n\\\n*again*", "Inspect\n\\\nagain"},
		{"Look at **src/main.go** and *foo_bar_baz*.", "Look at src/main.go and foo_bar_baz."},
		{"*.go **/*.ts a * b a*b*c foo_bar_baz _private_key", "*.go **/*.ts a * b a*b*c foo_bar_baz _private_key"},
		{"`**literal**` \\*escaped\\* **open", "`**literal**` \\*escaped\\* **open"},
		{"***\n**not closed\n_plain_ and *", "***\n**not closed\nplain and *"},
		{"* glob *.go, **/*.ts and **tests**", "* glob *.go, **/*.ts and tests"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			// Act and assert the stored snapshot first.
			require.Equal(t, tc.want, normalizeThinking(tc.input))
			for i := range tc.input {
				// Act with a deadline at each possible character boundary.
				var stream thinkingStream
				got := stream.push(tc.input[:i], false) + stream.push(tc.input[i:], true)
				// Assert the cutoff does not change the result.
				require.Equalf(t, tc.want, got, "split %q at %d", tc.input, i)
			}
		})
	}
}

// TestThinkingLookahead keeps a recent emphasis candidate after a long literal prefix.
func TestThinkingLookahead(t *testing.T) {
	t.Parallel()
	// Arrange an unresolved pointer and a short heading near the end of a long line.
	prefix := "*ptr " + strings.Repeat("x", 4096) + " "
	var stream thinkingStream

	// Act with a display deadline before the closing delimiter.
	first := stream.push(prefix+"**check", false)
	last := stream.push("** now", true)

	// Assert old literal text is visible without leaking the new marker.
	require.Equal(t, prefix, first)
	require.Equal(t, "check now", last)
}

// TestManagedThinkingDeadlines preserves partial markers across deadlines but drains them before the next item.
func TestManagedThinkingDeadlines(t *testing.T) {
	t.Parallel()
	// Arrange a working chat whose store records committed output in order.
	store := NewMockManagedRepository(gomock.NewController(t))
	var a chatActor
	a.manager = &Service{}
	a.manager.managed.services.Store = store
	a.epoch = 1
	var r ManagedRecord
	r.State.Epoch = 1
	r.State.Status = chat.Working
	r.State.Version.AttemptID = 1
	r.State.Delivery = execution.Acknowledged
	var saved []string
	store.EXPECT().ChangeChat(t.Context(), a.id, mo.None[chat.Intent](), mo.None[string](), gomock.Any()).DoAndReturn(
		func(
			_ context.Context, _ string, _ mo.Option[chat.Intent], _ mo.Option[string], decide ChatDecision,
		) (ChangeResult, error) {
			change, err := decide(r)
			saved = append(saved, change.Item.ID+":"+change.Item.Text)
			return decidedResult(r, change, chat.Receipt{}), err
		}).
		AnyTimes()
	var p execution.Progress
	p.Kind = execution.Thinking
	delta := func(id, text string) {
		p.Text = text
		e := NewOutputEvent(1, p).ForAttempt(1)
		e.ItemID, e.Delta = id, true
		require.NoError(t, a.observe(t.Context(), e))
		require.NoError(t, a.flushReady(t.Context()))
	}
	// Act across several display deadlines.
	delta("a", "Plan: *")
	delta("a", "*check")
	// Assert the plain prefix is available immediately, without an unconfirmed marker.
	require.Equal(t, []string{"a:Plan: "}, saved)
	// Act by closing the emphasis, switching items and forcing a command barrier.
	delta("a", " files*")
	delta("a", "* now")
	delta("b", "**unfinished")
	delta("c", "_pending")
	require.NoError(t, a.flush(t.Context()))
	// Assert no unmatched suffix is lost or assigned to another item.
	require.Equal(t, []string{"a:Plan: ", "a:check files now", "b:**unfinished", "c:_pending"}, saved)
}

// TestActorThinkingNormalization checks that only thinking is trimmed and blank thinking is dropped.
func TestActorThinkingNormalization(t *testing.T) {
	t.Parallel()

	// Arrange a running actor whose repository records all committed updates.
	a, repo, _ := newFaultActor(t, delegation.View{})
	a.view.Status = execution.Running
	var commits []TurnUpdate
	repo.EXPECT().CommitTurn(gomock.Any(), gomock.Any()).Times(2).
		DoAndReturn(func(_ context.Context, update TurnUpdate, _ ...TurnUpdate) (int64, error) {
			commits = append(commits, update)
			return int64(len(commits)), nil
		})

	thinkingProgress := func(text string) execution.Progress {
		return execution.Progress{
			NestedTools: nil,
			Background:  false,
			Kind:        execution.Thinking,
			Text:        text,
			Tool:        "",
			ToolServer:  "",
			ToolOutput:  "",
			ToolID:      "",
			Subject:     "",
			Args:        nil,
			Failed:      false,
		}
	}
	textProgress := func(text string) execution.Progress {
		return execution.Progress{
			NestedTools: nil,
			Background:  false,
			Kind:        execution.Text,
			Text:        text,
			Tool:        "",
			ToolServer:  "",
			ToolOutput:  "",
			ToolID:      "",
			Subject:     "",
			Args:        nil,
			Failed:      false,
		}
	}

	// Act with padded thinking, blank thinking and formatted answer text.
	require.NoError(
		t,
		a.recordOutput(t.Context(), NewOutputEvent(a.epoch, thinkingProgress("\n\n**step 1**  \r\n\n\nstep 2\n\n"))),
	)
	require.NoError(t, a.recordOutput(t.Context(), NewOutputEvent(a.epoch, thinkingProgress("  \n\n\t "))))
	require.NoError(t, a.recordOutput(t.Context(), NewOutputEvent(a.epoch, textProgress("**answer**\n\n"))))

	// Assert only substantive records reach the journal in stream order.
	require.Len(t, commits, 2)
	require.Equal(t, execution.Thinking, commits[0].Progress.Kind)
	require.Equal(t, "step 1\n\nstep 2", commits[0].Progress.Text)
	require.Equal(t, execution.Text, commits[1].Progress.Kind)
	require.Equal(t, "**answer**\n\n", commits[1].Progress.Text)
}
