//go:build integration

package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/testutil/upload"
)

// checkCodexControls observes a correlated steer, a late acknowledgement and a queued model change.
func checkCodexControls(
	t *testing.T,
	ctx context.Context,
	c *operator.ClientWithResponses,
	id string,
	wait func(func(*operator.WebTaskResponse) bool) *operator.WebTaskResponse,
	scenario string,
) {
	t.Helper()
	// Arrange an active turn and a queued turn on the same thread.
	v := wait(func(v *operator.WebTaskResponse) bool { return v.Chat.Controls.CanSteer })
	a := v.Chat
	controls := a.Controls
	require.Len(t, controls.Models, 2)
	require.Equal(t, "fixture", controls.Effective.Model)
	require.Equal(t, &operator.WebImageLimits{}, controls.Images)
	checkImageEdit(t, ctx, c, id)
	q, e := c.GetOperationWithResponse(ctx, "images")
	require.NoError(t, e)
	require.NotNil(t, q.JSON200)
	// Act during A. Invalid pairs and stale tabs must not replace the selection.
	choice := operator.WebSettings{
		OperationId:        "settings",
		Epoch:              a.Epoch,
		CapabilityRevision: controls.CapabilityRevision,
		Revision:           controls.SettingsRevision,
		Model:              "next",
		Thinking:           "high",
	}
	r, e := c.ChangeSettingsWithResponse(ctx, id, choice)
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)
	choice.Thinking = "low"
	r, e = c.ChangeSettingsWithResponse(ctx, id, choice)
	require.NoError(t, e)
	require.NotNil(t, r.JSON202, string(r.Body))
	choice.OperationId = "stale"
	r, e = c.ChangeSettingsWithResponse(ctx, id, choice)
	require.NoError(t, e)
	require.NotNil(t, r.JSON409)
	steer := func(text string) *operator.SendMessageResponse {
		var images [][]byte
		if text == "guide" {
			images = append(images, screenshot(t, "png"))
		}
		r, err := upload.SendMessage(ctx, t, c, id, operator.WebMessage{
			Binding:            nil,
			OperationId:        text,
			Text:               text,
			SteerAttempt:       a.AttemptId,
			Command:            nil,
			Epoch:              &a.Epoch,
			CapabilityRevision: &controls.CapabilityRevision,
		}, images...)
		require.NoError(t, err)
		return r
	}
	// Assert an attested delivery does not consume pending settings.
	require.NotNil(t, steer("guide").JSON202)
	read := func(op string) *operator.WebReceipt {
		receipt, err := c.GetOperationWithResponse(ctx, op)
		require.NoError(t, err)
		require.NotNil(t, receipt.JSON200)
		return receipt.JSON200
	}
	if scenario == "steer-disconnect" {
		// Assert a lost reply interrupts the turn but cannot undo the matching user item.
		ended := wait(func(v *operator.WebTaskResponse) bool { return v.Chat.Status == "failed" })
		require.Equal(t, "completed", read("guide").Disposition)
		var delivered []string
		for _, event := range ended.Timeline {
			if event.Kind == "steer_posted" {
				require.Equal(t, *a.AttemptId, event.Outgoing.AttemptId)
				delivered = append(delivered, event.Outgoing.Text)
			}
		}
		require.Equal(t, []string{"guide"}, delivered)
		require.True(t, ended.Chat.Controls.Paused)
		return
	}
	first := wait(func(v *operator.WebTaskResponse) bool { return read("guide").Disposition == "completed" })
	require.True(t, first.Chat.Controls.Pending)
	require.Equal(t, "fixture", first.Chat.Controls.Effective.Model)
	if scenario == "text-only" {
		// Act with a text-only next model. Only Steer can still carry an image on the current turn.
		require.Nil(t, first.Chat.Controls.Images)
		require.NotNil(t, first.Chat.Controls.SteerImages)
		blocked, err := upload.QueueMessage(ctx, t, c, id, operator.WebQueuedMessage{
			Binding:     nil,
			OperationId: "blocked",
			Text:        "do not split",
		}, screenshot(t, "png"))
		require.NoError(t, err)
		require.NotNil(t, blocked.JSON409)
		problem, err := blocked.JSON409.AsWebCommandError()
		require.NoError(t, err)
		require.Equal(t, new("images"), problem.Field)
	}
	// Act on an explicit refusal. The user input stays recoverable and A remains steerable.
	require.NotNil(t, steer("decline").JSON202)
	declined := wait(func(v *operator.WebTaskResponse) bool {
		if !v.Chat.Controls.CanSteer {
			return false
		}
		hasException := slices.ContainsFunc(v.Chat.Controls.Steering, func(correction operator.WebSteeringItem) bool {
			return correction.OperationId == "decline" && correction.Exception != nil
		})
		return hasException && read("decline").Disposition == "failed"
	})
	var refused []string
	for _, correction := range declined.Chat.Controls.Steering {
		if correction.OperationId == "decline" {
			refused = append(refused, correction.Text)
			require.Equal(t, operator.WebOutgoingExceptionStatusNotDelivered, correction.Exception.Status)
		}
	}
	require.Equal(t, []string{"decline"}, refused)
	// Act with a native reply that does not prove delivery before target closure.
	unproven := "late"
	switch scenario {
	case "controls":
		unproven = "internal"
	case "controls-malformed":
		unproven = "malformed"
	}
	require.NotNil(t, steer(unproven).JSON202)
	if strings.HasPrefix(scenario, "controls") {
		// Arrange the next reply after its settings readback, not its provisional Steering controls.
		second := wait(func(v *operator.WebTaskResponse) bool {
			return v.Chat.Controls.CanSteer && *v.Chat.AttemptId == 2 && !v.Chat.Controls.Pending
		})
		// Act against the new capabilities, first with the stale reply target, then with the current one.
		controls = second.Chat.Controls
		require.NotNil(t, steer("stale-turn").JSON409)
		a = second.Chat
		finish := steer("finish")
		require.NotNil(t, finish.JSON202, string(finish.Body))
	}
	firstEnd := int64(2)
	if scenario == "text-only" {
		firstEnd = 1
	}
	after := wait(func(v *operator.WebTaskResponse) bool { return v.Chat.CanSend && *v.Chat.AttemptId == firstEnd })
	// Assert no fallback, no write to B and native readback only on B.
	require.NotNil(t, steer("obsolete").JSON409)
	require.Equal(t, "uncertain", read(unproven).Disposition)
	assertCorrectionPlacement(t, after, read(unproven), unproven)
	switch scenario {
	case "clamp", "text-only":
		require.True(t, after.Chat.Controls.Pending)
		require.True(t, after.Chat.Controls.Paused)
		if scenario == "text-only" {
			require.NotNil(t, after.Chat.Controls.Overflow)
			require.False(t, after.Chat.Controls.CanResume)
			require.Equal(t, "acknowledged", *after.Chat.Delivery)
			require.Equal(t, "completed", string(*after.Chat.Outcome))
		} else {
			require.Nil(t, after.Chat.Error)
			require.Nil(t, after.Chat.Delivery)
			require.NotNil(t, after.Chat.Controls.Hold)
			require.Equal(t, operator.Selection, after.Chat.Controls.Hold.Kind)
		}
		require.Equal(t, "fixture", after.Chat.Controls.Effective.Model)
		require.Len(t, after.Chat.Controls.Queue, 1)
		require.Equal(t, "B", after.Chat.Controls.Queue[0].Text)
		require.Len(t, after.Chat.Controls.Queue[0].Images, 2)
		// Assert a tab that missed the failed claim cannot mutate the returned item.
		stale, err := upload.EditQueuedMessage(ctx, t, c, id, *q.JSON200.ItemId, operator.WebEditMessage{
			Binding:     nil,
			EditOwner:   "tab",
			ImageIds:    []string{},
			OperationId: "old-edit",
			Revision:    *q.JSON200.Revision,
			Text:        "obsolete",
		})
		require.NoError(t, err)
		require.NotNil(t, stale.JSON409)
		if scenario == "text-only" {
			// Act by correcting the model and resuming the held claim without uploading again.
			choice.Model, choice.Thinking, choice.OperationId = "fixture", "high", "correct"
			choice.Revision = after.Chat.Controls.SettingsRevision
			choice.CapabilityRevision = after.Chat.Controls.CapabilityRevision
			correction, changeErr := c.ChangeSettingsWithResponse(ctx, id, choice)
			require.NoError(t, changeErr)
			if correction.JSON409 != nil {
				// The pending native readback can refresh the capability guard after the previous snapshot.
				conflict, conflictErr := correction.JSON409.AsWebCommandError()
				require.NoError(t, conflictErr)
				require.NotNil(t, conflict.Current)
				require.Equal(t, choice.Revision, conflict.Current.Controls.SettingsRevision)
				require.Greater(t, conflict.Current.Controls.CapabilityRevision, choice.CapabilityRevision)
				choice.CapabilityRevision = conflict.Current.Controls.CapabilityRevision
				correction, changeErr = c.ChangeSettingsWithResponse(ctx, id, choice)
				require.NoError(t, changeErr)
			}
			require.NotNil(t, correction.JSON202, string(correction.Body))
			resumed, resumeErr := c.ResumeQueueWithResponse(ctx, id, operator.WebResumeQueue{
				OperationId: "resume-images",
				Revision:    after.Chat.Controls.QueueRevision,
			})
			require.NoError(t, resumeErr)
			require.NotNil(t, resumed.JSON202)
			complete := wait(func(v *operator.WebTaskResponse) bool { return v.Chat.CanSend && *v.Chat.AttemptId == 2 })
			// Assert the queued message and both original image identities survived the blocked claim.
			require.Equal(t, "completed", string(*complete.Chat.Outcome))
			require.Empty(t, complete.Chat.Controls.Queue)
			var seen int
			for _, event := range complete.Timeline {
				if event.Kind == "ordinary_posted" && event.Outgoing.AttemptId == 2 {
					seen++
					require.Equal(t, after.Chat.Controls.Queue[0].Images, event.Outgoing.Images)
				}
			}
			require.Equal(t, 1, seen)
		}
		return
	}
	require.Equal(t, "completed", read("finish").Disposition)
	var delivered []string
	for _, event := range after.Timeline {
		if event.Kind == "steer_posted" && event.Outgoing.Exception == nil {
			delivered = append(delivered, event.Outgoing.Text)
			if event.Outgoing.Text == "guide" {
				require.NotNil(t, event.Outgoing.Images)
				require.Len(t, event.Outgoing.Images, 1)
			}
		}
	}
	require.Equal(t, []string{"guide", "finish"}, delivered)
	require.Equal(t, "next", after.Chat.Controls.Effective.Model)
	require.False(t, after.Chat.Controls.Pending)
}

// assertCorrectionPlacement verifies an uncertain correction retains recoverable content at its durable cursor.
func assertCorrectionPlacement(
	t *testing.T,
	view *operator.WebTaskResponse,
	receipt *operator.WebReceipt,
	text string,
) {
	t.Helper()
	require.NotNil(t, receipt.PlacementCursor)
	for _, row := range view.Timeline {
		if row.Cursor == *receipt.PlacementCursor {
			require.Equal(t, "steer_posted", row.Kind)
			require.Equal(t, receipt.OperationId, row.Outgoing.OperationId)
			require.Equal(t, text, row.Outgoing.Text)
			require.Equal(t, operator.WebOutgoingExceptionStatusUncertain, row.Outgoing.Exception.Status)
			return
		}
	}
	t.Fatalf("missing correction placement at cursor %d", *receipt.PlacementCursor)
}

// replyInputFailure returns the same native error variants for correlated starts and steers.
func replyInputFailure(id int, variant string, write func(any)) {
	failure := map[string]any{"message": "denied"}
	switch variant {
	case "internal":
		failure["code"] = -32603
	case "malformed":
		// No code: the envelope is not a valid JSON-RPC refusal.
	default:
		failure["code"] = -32602
	}
	write(map[string]any{"id": id, "error": failure})
}

// replyControl drives delivery both before and after the acknowledgement.
func replyControl(
	t *testing.T,
	scenario string,
	id int,
	method string,
	p map[string]any,
	reply, write func(any),
	line func(string),
) {
	t.Helper()
	switch method {
	case "model/list":
		switch scenario {
		case "catalog-malformed":
			replyInputFailure(id, "malformed", write)
			return
		case "catalog-unsupported":
			write(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "no catalog"}})
			return
		case "catalog-failed":
			write(map[string]any{"id": id, "error": map[string]any{
				"code":    -32603,
				"message": "gateway unavailable echo:" + os.Getenv("SUBFLEET_MANAGED_PROOF"),
				"data": map[string]string{
					"reason": "refresh_failed", "access_token": "fixture-secret",
					"password": "space fixture-secret", "authorization": "Basic fixture-secret",
				},
			}})
			return
		}
		next := []string{"text"}
		if scenario != "text-only" {
			next = append(next, "image")
		}
		current := map[string]any{
			"model":                     "fixture",
			"hidden":                    scenario == "catalog-hidden",
			"inputModalities":           []string{"text", "image"},
			"supportedReasoningEfforts": []any{map[string]string{"reasoningEffort": "high"}},
		}
		alternative := map[string]any{
			"model":                     "next",
			"inputModalities":           next,
			"supportedReasoningEfforts": []any{map[string]string{"reasoningEffort": "low"}},
		}
		if scenario == "catalog-hidden" {
			// Arrange a provider-scoped catalog that omits hidden rows unless explicitly requested.
			require.Equal(t, "fixture-provider", p["modelProvider"])
			switch {
			case p["includeHidden"] != true:
				reply(map[string]any{"data": []any{alternative}})
			case p["cursor"] == nil:
				reply(map[string]any{"data": []any{alternative}, "nextCursor": "more"})
			default:
				require.Equal(t, "more", p["cursor"])
				reply(map[string]any{"data": []any{current}})
			}
			return
		}
		reply(map[string]any{"data": []any{current, alternative}})
	case "thread/settings/update":
		require.Equal(t, "next", p["model"])
		require.Equal(t, "low", p["effort"])
		model, effort := "next", "low"
		switch scenario {
		case "clamp":
			model = "fixture"
		case "text-only":
			// An eager idle update may read back the unchanged effective pair after Queue is blocked.
			model, effort = "fixture", "high"
		}
		write(map[string]any{"method": "thread/settings/updated", "params": map[string]any{
			"threadId": "native", "threadSettings": map[string]string{"model": model, "effort": effort},
		}})
		reply(struct{}{})
	case "turn/steer":
		text := p["input"].([]any)[0].(map[string]any)["text"].(string)
		if text == "guide" {
			assertNativeImage(t, p["input"].([]any)[1], "png")
		}
		if text == "decline" {
			replyInputFailure(id, text, write)
			return
		}
		if text == "finish" {
			require.Equal(t, "second", p["expectedTurnId"])
			// Confirm via an early user item, before the RPC response.
			write(map[string]any{"method": "item/started", "params": map[string]any{
				"threadId": "native",
				"turnId":   "second",
				"item": map[string]any{
					"type":     "userMessage",
					"id":       "last",
					"clientId": p["clientUserMessageId"],
					"content":  p["input"],
				},
			}})
			reply(map[string]string{"turnId": "second"})
			line(
				`{"method":"turn/completed","params":{"threadId":"native","turn":{"id":"second","status":"completed"}}}`,
			)
			return
		}
		require.Equal(t, "turn", p["expectedTurnId"])
		if text == "late" || text == "internal" || text == "malformed" {
			if text == "late" {
				reply(map[string]string{"turnId": "turn"})
			} else {
				replyInputFailure(id, text, write)
			}
			line(
				`{"method":"turn/completed","params":{"threadId":"native","turn":{"id":"turn","status":"completed"}}}`,
			)
			return
		}
		if scenario != "steer-disconnect" && scenario != "clamp" {
			reply(map[string]string{"turnId": "turn"})
		}
		write(
			map[string]any{
				"method": "item/started",
				"params": map[string]any{
					"threadId": "native",
					"turnId":   "turn",
					"item": map[string]any{
						"type":     "userMessage",
						"id":       "steered",
						"clientId": p["clientUserMessageId"],
						"content":  p["input"],
					},
				},
			},
		)
		if scenario == "clamp" {
			// An explicit error cannot undo delivery already proven by the user item.
			replyInputFailure(id, "refusal", write)
		}
	}
}
