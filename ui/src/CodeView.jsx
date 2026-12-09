import { useMantineColorScheme } from '@mantine/core'
import { CodeBlock, solarizedDark, solarizedLight } from 'react-code-blocks'

// Code blocks use react-code-blocks (Prism) so line numbers belong to the
// rendered lines instead of a separate gutter that can drift out of sync.
// Its built-in light/dark themes are switched along with Mantine's scheme.
const CODE_THEMES = {
  light: solarizedLight,
  dark: solarizedDark,
}

const CODE_PANEL_STYLE = {
  flex: 1,
  minWidth: 0,
  minHeight: 0,
  height: '100%',
  display: 'flex',
  flexDirection: 'column',
  overflow: 'hidden',
  border:
    '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
  borderRadius: 'var(--mantine-radius-md)',
}

const CODE_LINE_HEIGHT = 1.6

// Inline task diff/error block. Preserves Ansible's formatting, scrolls long
// output independently, and does not stretch the tasks table.
export const TASK_LOG_STYLE = {
  margin: 0,
  maxHeight: 220,
  overflow: 'auto',
  padding: 'var(--mantine-spacing-xs)',
  background: 'var(--mantine-color-default)',
  border:
    '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
  borderRadius: 'var(--mantine-radius-xs)',
  whiteSpace: 'pre-wrap',
  wordBreak: 'break-word',
  fontFamily: 'var(--mantine-font-family-monospace)',
  fontSize: 'var(--mantine-font-size-xs)',
}

// Prefer the file extension when one is available; otherwise guess from the
// content so raw fact strings and pasted snippets still get highlighted.
function detectCodeLanguage(code, path) {
  const ext = String(path ?? '')
    .split('.')
    .pop()
    ?.toLowerCase()
  if (ext === 'yaml' || ext === 'yml') return 'yaml'
  if (ext === 'json') return 'json'
  if (ext === 'ini' || ext === 'cfg' || ext === 'conf') return 'ini'

  const text = String(code).trim()
  if (!text) return 'text'
  try {
    JSON.parse(text)
    return 'json'
  } catch {
    /* not JSON */
  }
  if (/^\[[^\]]+\]\s*$/m.test(text)) return 'ini'
  if (/^---\s*$/m.test(text) || /^\s*(?:-\s+)?[\w."'-]+\s*:/m.test(text))
    return 'yaml'
  return 'text'
}

// CodeView renders raw files (playbooks, inventories) and JSON facts with
// Prism line numbers. The same component covers both so facts get stable
// source line numbers rather than row numbers from a collapsible tree.
export function CodeView({ code, language, path }) {
  const { colorScheme } = useMantineColorScheme()
  const theme = CODE_THEMES[colorScheme] ?? solarizedLight
  // Ignore a trailing newline: it would otherwise render as an extra,
  // empty numbered line in the highlighter.
  const text = String(code ?? '').replace(/\n+$/, '')
  const lang = language || detectCodeLanguage(text, path)

  return (
    <div
      className="code-view"
      style={{ ...CODE_PANEL_STYLE, background: theme.backgroundColor }}
    >
      <CodeBlock
        text={text}
        language={lang}
        theme={theme}
        showLineNumbers
        customStyle={{
          flex: 1,
          minHeight: 0,
          margin: 0,
          padding: 'var(--mantine-spacing-sm)',
          overflow: 'auto',
          borderRadius: 0,
          fontFamily: 'var(--mantine-font-family-monospace)',
          fontSize: 12,
          lineHeight: CODE_LINE_HEIGHT,
        }}
        codeContainerStyle={{
          fontFamily: 'var(--mantine-font-family-monospace)',
          fontSize: 12,
          lineHeight: CODE_LINE_HEIGHT,
        }}
      />
    </div>
  )
}
