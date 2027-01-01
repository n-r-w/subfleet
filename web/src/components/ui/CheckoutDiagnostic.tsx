import { DisclosureSummary } from './Disclosure';

/** Multiple selectors can refer to a checkout that is no longer available. */
const gone = 'Checkout is no longer available';
/** No workspace is recorded for this chat. */
export const noWorkingDirectory = 'This chat has no registered working directory.';
/** Checkout failures shared by the Files and Terminal APIs. */
const messages = new Map([
  ['missing_directory', 'Working directory not found'],
  ['stale_checkout', gone],
  ['unknown_session', gone],
  ['protected_path', 'Directory is protected'],
  ['no_working_directory', noWorkingDirectory],
]);
/** Disclosure label for the original daemon message. */
const detailsLabel = 'Technical details';

/** Returns a human explanation only for checkout-wide failures. */
export function checkoutMessage(code?: string) {
  return code && messages.get(code);
}

/** Keep the original diagnostic available without repeating internal wrappers in the summary. */
export function CheckoutDiagnostic({
  code,
  message,
}: {
  /** Structured checkout failure. */ code?: string;
  /** Verbatim diagnostic. */ message: string;
}) {
  const summary = checkoutMessage(code);
  return summary ? (
    <div>
      {summary}
      <details>
        <DisclosureSummary>{detailsLabel}</DisclosureSummary>
        {message}
      </details>
    </div>
  ) : (
    <span>{message}</span>
  );
}
