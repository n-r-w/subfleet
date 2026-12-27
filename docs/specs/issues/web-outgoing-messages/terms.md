# Outgoing messages: terms

[Workbench glossary](../../features/web-workbench/terms.md) defines the operator and the top-level orchestrator. Here the **assistant** is the top-level orchestrator in a managed Workbench chat.

- **Draft:** text or attachments still being composed, not submitted to Subfleet.
- **Outgoing message:** one instruction the operator submits, including any attachments. Submitting the same words twice creates two messages.
- **Acceptance:** Subfleet has taken responsibility for the message. This does not establish that the assistant received it.
- **Current reply:** the assistant's work on the instruction or group already being prepared or answered, including time spent using tools. Another reply in the same chat is not the same target.
- **Send:** an instruction that starts a reply while the chat is idle.
- **Steer:** a correction addressed only to the current reply.
- **Queue:** an instruction for later work. Several queued messages can be answered together and still be distinct messages.
- **Temporarily unavailable Steer:** the chat supports corrections for a particular reply, but cannot take the next correction yet. This differs from a chat that does not support Steer.
- **Delivery:** the assistant has taken in the message for its intended work. This does not mean the assistant has acted on it or completed a reply.
- **Waiting for delivery:** Subfleet has accepted the message and delivery is still pending.
- **Steering:** corrections visible above the editor until they can enter history. This label does not assert whether the assistant has received them.
- **Withdraw:** remove a pending instruction while Subfleet can still guarantee it will not be sent.
- **Edit hold:** a temporary block on dispatch while editing. Cancel ends the edit without withdrawing the saved message.
- **Safe break:** a point between complete logical output blocks where inserting a correction cannot separate fragments of one assistant message.
- **Not delivered:** the message is known not to have reached its intended work. **Delivery uncertain** means the outcome cannot be established; trying again may repeat the instruction.
