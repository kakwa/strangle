import { useMantineColorScheme } from '@mantine/core'
import { Code } from '@sugar-high/react'
import { monokai } from '@sugar-high/react/themes'
import { lang as sugarHighLang } from 'sugar-high/lang'

// Code blocks use the read-only Code component from @sugar-high/react with
// its monokai theme: sugar-high highlighting, native line numbers, and the
// theme's light/dark palettes applied through --sh-* CSS variables. The
// optional style prop lets inline callers cap the panel height (e.g. inside
// a table row) without duplicating the theme plumbing.
const CODE_PANEL_STYLE = {
  flex: 1,
  minWidth: 0,
  minHeight: 0,
  height: '100%',
  overflow: 'auto',
  padding: 'var(--mantine-spacing-sm)',
  border:
    '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
  borderRadius: 'var(--mantine-radius-md)',
}

// Prefer the file extension when one is available; otherwise guess from the
// content so raw fact strings and pasted snippets still get highlighted.
// sugar-high has no ini grammar, so ini-style config files render as shell,
// which covers their # comments and key = value shapes.
function detectCodeLanguage(code, path) {
  const ext = String(path ?? '')
    .split('.')
    .pop()
    ?.toLowerCase()
  if (ext === 'yaml' || ext === 'yml') return 'yaml'
  if (ext === 'json') return 'json'
  if (ext === 'ini' || ext === 'cfg' || ext === 'conf') return 'shell'

  const text = String(code).trim()
  if (!text) return 'plaintext'
  try {
    JSON.parse(text)
    return 'json'
  } catch {
    /* not JSON */
  }
  if (/^\[[^\]]+\]\s*$/m.test(text)) return 'shell'
  if (/^---\s*$/m.test(text) || /^\s*(?:-\s+)?[\w."'-]+\s*:/m.test(text))
    return 'yaml'
  return 'plaintext'
}

export function CodeView({ code, language, path, style }) {
  const { colorScheme } = useMantineColorScheme()
  // Ignore a trailing newline: it would otherwise render as an extra,
  // empty numbered line.
  const text = String(code ?? '').replace(/\n+$/, '')
  // Callers may pass aliases ("text", "yml"); Code expects canonical
  // language names, and anything unrecognized falls back to detection.
  const lang = sugarHighLang(language) || detectCodeLanguage(text, path)

  return (
    <Code
      className="code-view"
      lang={lang}
      lineNumbers
      fontSize={12}
      theme={monokai}
      // The monokai theme resolves its colors with CSS light-dark(), which
      // follows the element's color-scheme. Bind that to Mantine's scheme so
      // code blocks track the app's theme toggle, not the OS preference.
      style={{
        ...CODE_PANEL_STYLE,
        colorScheme: colorScheme === 'dark' ? 'dark' : 'light',
        ...style,
      }}
    >
      {text}
    </Code>
  )
}
