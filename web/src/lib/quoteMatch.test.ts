import { describe, expect, it } from 'vitest';
import {
  findVerbatimQuoteRange,
  isUnicodeSpace,
  normalizeQuoteText,
  splitHighlightedSegments,
} from './quoteMatch';

describe('quoteMatch (isomorphic with Go workspace.NormalizeQuoteText)', () => {
  it('matches Unicode whitespace identically to Go unicode.IsSpace', () => {
    expect(isUnicodeSpace(0x0020)).toBe(true);
    expect(isUnicodeSpace(0x0009)).toBe(true);
    expect(isUnicodeSpace(0x000a)).toBe(true);
    expect(isUnicodeSpace(0x000d)).toBe(true);
    expect(isUnicodeSpace(0x0085)).toBe(true); // NEL: included in Go unicode.IsSpace
    expect(isUnicodeSpace(0x00a0)).toBe(true); // NBSP
    expect(isUnicodeSpace(0x3000)).toBe(true); // Ideographic full-width space
    expect(isUnicodeSpace(0x2003)).toBe(true); // EM space
    expect(isUnicodeSpace(0x2028)).toBe(true); // Line separator
    expect(isUnicodeSpace(0xfeff)).toBe(false); // BOM: excluded in Go unicode.IsSpace
    expect(isUnicodeSpace('水'.codePointAt(0)!)).toBe(false);
  });

  it('matches verbatim quotes spanning multiple lines, indentation, and full-width spaces', () => {
    const source = [
      '邱工现场纪要：',
      '  十六万以内可以走\u3000单一来源，',
      '\t\t超过就必须公开招标。',
      '后续再核对水深。',
    ].join('\n');

    const quote = '  十六万以内可以走单一来源，超过就必须公开招标。 \n';
    const range = findVerbatimQuoteRange(source, quote);

    expect(range).not.toBeNull();
    expect(source.slice(range!.start, range!.end)).toBe(
      '十六万以内可以走\u3000单一来源，\n\t\t超过就必须公开招标。'
    );
  });

  it('handles NEL (U+0085), CRLF, and NBSP consistently with Go NormalizeQuoteText', () => {
    const source = '前缀\u0085单价\u00a0不超过\r\n十二万后缀';
    const quote = '单价不超过十二万';

    expect(normalizeQuoteText('单价\u0085\u00a0\r\n不超过')).toBe('单价不超过');
    const range = findVerbatimQuoteRange(source, quote);
    expect(range).not.toBeNull();
    expect(source.slice(range!.start, range!.end)).toBe('单价\u00a0不超过\r\n十二万');
  });

  it('preserves UTF-16 surrogate pairs for emoji and astral CJK characters', () => {
    const source = '备注🌊 水下\n🚀 𠮷野家测试 结束';
    const quote = '🌊水下🚀𠮷野';
    const range = findVerbatimQuoteRange(source, quote);

    expect(range).not.toBeNull();
    expect(source.slice(range!.start, range!.end)).toBe('🌊 水下\n🚀 𠮷野');

    // Quote ending on an astral character must include both UTF-16 code units.
    const emojiEndRange = findVerbatimQuoteRange(source, '水下🚀');
    expect(emojiEndRange).not.toBeNull();
    expect(source.slice(emojiEndRange!.start, emojiEndRange!.end)).toBe('水下\n🚀');
  });

  it('strips leading and trailing whitespace from matched bounds', () => {
    const source = '   \n\t  关键原话在此  \n  ';
    const range = findVerbatimQuoteRange(source, ' \n 关键原话在此 \t ');

    expect(range).not.toBeNull();
    expect(source.slice(range!.start, range!.end)).toBe('关键原话在此');
  });

  it('returns null on empty, whitespace-only, or unmatched quotes', () => {
    const source = '沧汀水下科技测试原文';
    expect(findVerbatimQuoteRange(source, '')).toBeNull();
    expect(findVerbatimQuoteRange(source, '   \n\t\u3000 ')).toBeNull();
    expect(findVerbatimQuoteRange('', '沧汀')).toBeNull();
    expect(findVerbatimQuoteRange(source, '不存在的句子')).toBeNull();
  });

  it('splits source text into accurate highlighted segments', () => {
    const source = '开头段落。\n  需要高亮的\n跨行原话  \n结尾段落。';
    const segments = splitHighlightedSegments(source, '需要高亮的跨行原话');

    expect(segments).toEqual([
      { text: '开头段落。\n  ', highlighted: false },
      { text: '需要高亮的\n跨行原话', highlighted: true },
      { text: '  \n结尾段落。', highlighted: false },
    ]);

    expect(splitHighlightedSegments('整段命中', '整段命中')).toEqual([
      { text: '整段命中', highlighted: true },
    ]);

    expect(splitHighlightedSegments('无匹配文本', '缺失')).toEqual([
      { text: '无匹配文本', highlighted: false },
    ]);

    expect(splitHighlightedSegments('纯原文')).toEqual([
      { text: '纯原文', highlighted: false },
    ]);

    expect(splitHighlightedSegments('')).toEqual([]);
  });
});
