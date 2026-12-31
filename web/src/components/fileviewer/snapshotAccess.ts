/** A known missing file can retain its bytes, but denied or unclassified access cannot. */
export function deniesSnapshot({ status, code }: { status: number; code?: string }) {
  return (
    status === 403 ||
    code === 'permission_denied' ||
    code === 'protected_path' ||
    code === 'grant_invalid' ||
    code === 'non_regular_file' ||
    (status === 404 && code !== 'file_not_found')
  );
}
