/** Leaves enough trailing characters to identify common build variants and extensions. */
const fileNameTailLength = 16;

/** Splits a displayed filename into a flexible beginning and a protected ending. */
export function fileNameParts(name: string): [string, string] {
  const characters = Array.from(name);
  const tailLength = Math.min(fileNameTailLength, Math.floor(characters.length / 2));
  const split = characters.length - tailLength;
  return [characters.slice(0, split).join(''), characters.slice(split).join('')];
}
