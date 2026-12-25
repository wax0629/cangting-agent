/** Half-open UTF-16 code unit range `[start, end)` within a source string. */
export interface QuoteRange {
  start: number;
  end: number;
}

/** A contiguous text slice tagged with whether it belongs to the matched quote. */
export interface HighlightSegment {
  text: string;
  highlighted: boolean;
}

/**
 * Matches Go's `unicode.IsSpace` (Unicode White_Space property) exactly,
 * including U+0085 (NEL) and excluding U+FEFF (BOM), so JS normalization stays
 * 100% isomorphic with `workspace.NormalizeQuoteText`.
 */
export function isUnicodeSpace(codePoint: number): boolean {
  if (codePoint <= 0xff) {
    return (
      codePoint === 0x20 ||
      (codePoint >= 0x09 && codePoint <= 0x0d) ||
      codePoint === 0x85 ||
      codePoint === 0xa0
    );
  }
  if (codePoint >= 0x2000 && codePoint <= 0x200a) {
    return true;
  }
  return (
    codePoint === 0x1680 ||
    codePoint === 0x2028 ||
    codePoint === 0x2029 ||
    codePoint === 0x202f ||
    codePoint === 0x205f ||
    codePoint === 0x3000
  );
}

/** Strips all Unicode whitespace code points, matching Go `workspace.NormalizeQuoteText`. */
export function normalizeQuoteText(text: string): string {
  let out = '';
  for (let i = 0; i < text.length; ) {
    const cp = text.codePointAt(i)!;
    const step = cp > 0xffff ? 2 : 1;
    if (!isUnicodeSpace(cp)) {
      out += step === 1 ? text[i] : text.slice(i, i + 2);
    }
    i += step;
  }
  return out;
}

/**
 * Finds the exact UTF-16 `[start, end)` span in `sourceText` whose whitespace-stripped
 * contents match `quote` verbatim, excluding leading/trailing whitespace around the match.
 */
export function findVerbatimQuoteRange(
  sourceText: string,
  quote: string
): QuoteRange | null {
  const normQuote = normalizeQuoteText(quote);
  if (normQuote.length === 0 || sourceText.length === 0) {
    return null;
  }

  // Track the original UTF-16 index for every UTF-16 code unit in the compact string,
  // preserving surrogate pairs so emoji/astral characters map cleanly back to source slices.
  let compact = '';
  const utf16Offsets: number[] = [];

  for (let i = 0; i < sourceText.length; ) {
    const cp = sourceText.codePointAt(i)!;
    const step = cp > 0xffff ? 2 : 1;
    if (!isUnicodeSpace(cp)) {
      if (step === 1) {
        compact += sourceText[i];
        utf16Offsets.push(i);
      } else {
        compact += sourceText.slice(i, i + 2);
        utf16Offsets.push(i, i + 1);
      }
    }
    i += step;
  }

  const matchStart = compact.indexOf(normQuote);
  if (matchStart < 0) {
    return null;
  }

  const start = utf16Offsets[matchStart];
  const end = utf16Offsets[matchStart + normQuote.length - 1] + 1;
  return { start, end };
}

/** Splits `sourceText` into plain and highlighted segments for verbatim quote rendering. */
export function splitHighlightedSegments(
  sourceText: string,
  quote?: string
): HighlightSegment[] {
  if (!sourceText) {
    return [];
  }
  if (!quote) {
    return [{ text: sourceText, highlighted: false }];
  }

  const range = findVerbatimQuoteRange(sourceText, quote);
  if (!range) {
    return [{ text: sourceText, highlighted: false }];
  }

  const segments: HighlightSegment[] = [];
  if (range.start > 0) {
    segments.push({ text: sourceText.slice(0, range.start), highlighted: false });
  }
  segments.push({ text: sourceText.slice(range.start, range.end), highlighted: true });
  if (range.end < sourceText.length) {
    segments.push({ text: sourceText.slice(range.end), highlighted: false });
  }
  return segments;
}
