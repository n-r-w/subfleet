/** Preserves the parent, filename and locator when there is no room for the full path. */
export function PathLabel({ text }: { text: string }) {
  const file = text.lastIndexOf('/');
  const parent = file > 0 ? text.lastIndexOf('/', file - 1) : -1;
  const split = parent + 1;
  return (
    <>
      {split > 0 && <span className="sf-path-label-prefix">{text.slice(0, split)}</span>}
      <span className="sf-path-label-suffix">{text.slice(split)}</span>
    </>
  );
}
