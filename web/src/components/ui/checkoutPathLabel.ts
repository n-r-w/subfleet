/** Keep the checkout and its parent visible in narrow switchers. */
export function checkoutPathLabel(path: string) {
  const parts = path.split('/');
  return parts.length > 3 ? `…/${parts.slice(-2).join('/')}` : path;
}
