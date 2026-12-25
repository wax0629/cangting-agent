# Third-Party Notices

This frontend (`web/`) adapts design tokens, high-density light-mode component patterns, and SVG status ring geometry from MIT-licensed open-source projects. No AGPL-licensed source code is included or referenced.

---

## Circle (`ln-dev7/circle`)

- **Repository**: https://github.com/ln-dev7/circle
- **License**: MIT License
- **Adapted Elements**:
  - Neutral light-surface CSS variable palette and spacing scale (`web/src/styles/index.css`)
  - Compact `Button` (`xxs` / `xs` / `sm`), `Badge`, `Card`, and Radix-based UI primitive styling (`web/src/components/ui/*`)
  - Dashed status gear/ring and partial pie SVG status icon geometry (`web/src/components/ui/status-icon.tsx`)

```text
MIT License

Copyright (c) 2025 lndev-ui | Circle Template

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

---

## shadcn/ui & Radix UI Primitives

- **Projects**: https://ui.shadcn.com and https://www.radix-ui.com
- **License**: MIT License
- **Usage**: Accessible headless dialog, dropdown menu, popover, tabs, and tooltip primitives wrapped in Tailwind CSS v4 utility classes (`web/src/components/ui/*`).
