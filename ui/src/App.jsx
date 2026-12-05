import { Fragment, lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  IconActivity,
  IconBook,
  IconKey,
  IconLayoutSidebar,
  IconLock,
  IconMoonStars,
  IconPlayerPlay,
  IconRefresh,
  IconSearch,
  IconServer,
  IconSun,
} from '@tabler/icons-react'
import {
  ActionIcon,
  Alert,
  AppShell,
  Badge,
  Burger,
  Button,
  Card,
  Center,
  Code,
  Group,
  Input,
  Loader,
  NativeSelect,
  PasswordInput,
  SimpleGrid,
  Stack,
  Table,
  Tabs,
  Text,
  Textarea,
  ThemeIcon,
  Title,
  UnstyledButton,
} from '@mantine/core'
import { useMantineColorScheme } from '@mantine/core'
import { useDebouncedValue, useDisclosure } from '@mantine/hooks'
import { CodeBlock, solarizedDark, solarizedLight } from 'react-code-blocks'
import {
  Link,
  Navigate,
  Route,
  Routes,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from 'react-router-dom'
import { NavbarSegmented } from './NavbarSegmented'
import LoginScreen from './LoginScreen'
import { createToken, fetchMe, fetchTokens, logout, removeToken } from './auth'

// Elements is a large bundle; load it only when the API reference is opened.
const ApiScreen = lazy(() => import('./ApiScreen.jsx'))

const V1 = '/api/v1'
const PAGE_SIZE = 50

// The only API layout is the versioned, project-scoped one. There are no flat
// aliases and no global hosts/runs/stats/playbooks endpoints.
function projectPath(project, resource = '') {
  const base = `${V1}/projects/${encodeURIComponent(project)}`
  return resource ? `${base}/${resource}` : base
}

function playbookPath(project, playbook, resource = '') {
  const base = `${projectPath(project)}/playbooks/${encodeURIComponent(playbook)}`
  return resource ? `${base}/${resource}` : base
}

function playbookHostPath(project, playbook, host, resource = '') {
  const base = `${playbookPath(project, playbook)}/hosts/${encodeURIComponent(host)}`
  return resource ? `${base}/${resource}` : base
}

function playbookFilePath(project, playbook, kind) {
  return `${playbookPath(project, playbook)}/files/${encodeURIComponent(kind)}`
}

// Run details are always scoped by playbook, and optionally by host. The host
// form also works for a queued manual run because that run stores the host as
// its Ansible limit.
function runApiPath(project, playbook, host, run) {
  const suffix = `runs/${encodeURIComponent(run)}`
  return host
    ? playbookHostPath(project, playbook, host, suffix)
    : playbookPath(project, playbook, suffix)
}

// Run IDs are uint64 nanosecond timestamps (about 1.8e18), far beyond
// Number.MAX_SAFE_INTEGER. JSON.parse would round them and links would point
// at a different, nonexistent run. Quote long integer literals while scanning
// the raw response so IDs survive as exact strings; digits inside JSON strings
// are left untouched.
function parseJSONWithStringIDs(text) {
  let out = ''
  let quoted = false
  let escaped = false
  for (let i = 0; i < text.length;) {
    const ch = text[i]
    if (quoted) {
      out += ch
      if (escaped) escaped = false
      else if (ch === '\\') escaped = true
      else if (ch === '"') quoted = false
      i += 1
      continue
    }
    if (ch === '"') {
      quoted = true
      out += ch
      i += 1
      continue
    }
    if (ch >= '0' && ch <= '9') {
      let end = i
      while (end < text.length && text[end] >= '0' && text[end] <= '9') end += 1
      const token = text.slice(i, end)
      const partOfFloat = /[-+eE.]$/.test(out) || '.eE'.includes(text[end] || '')
      out += token.length > 15 && !partOfFloat ? `"${token}"` : token
      i = end
      continue
    }
    out += ch
    i += 1
  }
  return JSON.parse(out)
}

async function readJSON(res) {
  return parseJSONWithStringIDs(await res.text())
}

async function requestError(res) {
  try {
    const body = await readJSON(res)
    if (body?.error) return new Error(body.error)
  } catch {
    // Non-JSON error body: fall back to the status code.
  }
  return new Error(`HTTP ${res.status}`)
}

async function triggerRun(url, comment) {
  const body = comment ? { comment } : {}
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) throw await requestError(res)
  return readJSON(res)
}

// List endpoints answer with { data: [...], _links: {...} }. Accept a bare
// array too so a stale mock or cached response cannot take down the UI.
function asArray(value) {
  if (Array.isArray(value)) return value
  if (value !== null && typeof value === 'object' && Array.isArray(value.data)) {
    return value.data
  }
  return []
}

function asObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? value
    : {}
}

function normalizeHosts(value) {
  const byName = new Map()
  for (const h of asArray(value)) {
    if (!h?.name) continue
    // Hosts are scoped to one project now, but keep the last record of a
    // duplicate name instead of rendering two identical rows.
    byName.set(h.name, h)
  }
  return [...byName.values()]
}

function normalizePlaybooks(value) {
  const list = Array.isArray(value)
    ? value
    : Array.isArray(value?.data)
      ? value.data
      : Object.values(asObject(value)).flatMap((pbs) => asArray(pbs))
  return list.map((pb) => {
    if (typeof pb === 'string') return { name: pb, playbook: '', inventory: '' }
    const hosts = Number(pb?.hosts)
    const failedHosts = Number(pb?.failed_hosts)
    const unreachableHosts = Number(pb?.unreachable_hosts)
    return {
      name: pb?.name ?? '',
      playbook: pb?.playbook ?? '',
      inventory: pb?.inventory ?? '',
      last_status: pb?.last_status ?? '',
      // Keep IDs as strings: they are uint64 timestamps and would be rounded
      // by Number(), producing a link to a different run.
      last_run_id: pb?.last_run_id ? String(pb.last_run_id) : '',
      last_run_at: pb?.last_run_at ?? null,
      hosts: Number.isFinite(hosts) ? hosts : 0,
      failed_hosts: Number.isFinite(failedHosts) ? failedHosts : 0,
      unreachable_hosts: Number.isFinite(unreachableHosts) ? unreachableHosts : 0,
    }
  })
}

// usePagedList walks a project list endpoint with the cursors advertised by
// the API. `match` is sent to the server so filtering happens before paging;
// local state keeps every page loaded so far until the scope or filter changes.
function usePagedList(resource, project, match, externalReloadKey = 0, group = '') {
  const [items, setItems] = useState([])
  const [links, setLinks] = useState(null)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState(null)
  const [reloadKey, setReloadKey] = useState(0)
  const inFlight = useRef(false)

  useEffect(() => {
    setItems([])
    setLinks(null)
    setError(null)
    if (!project) {
      setLoading(false)
      return undefined
    }
    let active = true
    setLoading(true)
    const qs = new URLSearchParams({ limit: String(PAGE_SIZE) })
    const needle = match.trim()
    if (needle) qs.set('match', needle)
    const groupFilter = group.trim()
    if (resource === 'hosts' && groupFilter) qs.set('group', groupFilter)
    ;(async () => {
      try {
        const res = await fetch(`${projectPath(project, resource)}?${qs}`)
        if (!res.ok) throw await requestError(res)
        const page = await readJSON(res)
        if (!active) return
        setItems(resource === 'hosts' ? normalizeHosts(page) : normalizePlaybooks(page))
        setLinks(asObject(page?._links))
        setError(null)
      } catch (err) {
        if (active) setError(err.message)
      } finally {
        if (active) setLoading(false)
      }
    })()
    return () => { active = false }
  }, [resource, project, match, group, reloadKey, externalReloadKey])

  const loadMore = useCallback(async () => {
    // The ref guards against repeated scroll events racing the state update;
    // links.next is the API's opaque cursor URL.
    if (!links?.next || inFlight.current) return
    inFlight.current = true
    setLoadingMore(true)
    try {
      const res = await fetch(links.next)
      if (!res.ok) throw await requestError(res)
      const page = await readJSON(res)
      const incoming = resource === 'hosts' ? normalizeHosts(page) : normalizePlaybooks(page)
      setItems((current) => {
        const seen = new Set(current.map((item) => item.name))
        const merged = [...current]
        for (const item of incoming) {
          if (seen.has(item.name)) continue
          seen.add(item.name)
          merged.push(item)
        }
        return merged
      })
      setLinks(asObject(page?._links))
      setError(null)
    } catch (err) {
      setError(err.message)
    } finally {
      inFlight.current = false
      setLoadingMore(false)
    }
  }, [links?.next, resource])

  const refresh = useCallback(() => setReloadKey((n) => n + 1), [])

  return {
    items, loading, loadingMore, error, loadMore, refresh,
    hasMore: Boolean(links?.has_more && links?.next),
  }
}

// A sentinel below the table loads the next page once it scrolls into view.
// A scroll listener on the capture phase also sees scrolling inside
// AppShell.Main, which is the element that actually scrolls on these pages.
// `watch` changes with the item count so a still-visible sentinel keeps loading
// until it leaves the viewport or the list is exhausted.
function InfiniteScrollSentinel({ enabled, hasMore, loading, watch, onLoadMore }) {
  const ref = useRef(null)

  useEffect(() => {
    const check = () => {
      if (!enabled || !hasMore || loading || !ref.current) return
      const rect = ref.current.getBoundingClientRect()
      if (rect.top <= window.innerHeight && rect.bottom >= 0) onLoadMore()
    }
    // Capture catches scroll events from the AppShell.Main scroll container.
    window.addEventListener('scroll', check, true)
    check()
    return () => window.removeEventListener('scroll', check, true)
  }, [enabled, hasMore, loading, watch, onLoadMore])

  return <div ref={ref} aria-hidden="true" style={{ height: 1 }} />
}

function playbookNames(detail) {
  return asArray(detail?.playbooks).map((pb) =>
    typeof pb === 'string' ? pb : pb?.name || pb?.playbook || '',
  ).filter(Boolean)
}

function fmtTime(t) {
  if (!t) return '—'
  return new Date(t).toLocaleString()
}

function fmtAgo(t) {
  if (!t) return '—'
  const diff = Date.now() - new Date(t).getTime()
  const m = Math.floor(diff / 60000)
  if (m < 1) return 'just now'
  if (m < 60) return `${m}m ago`
  const h = Math.floor(m / 60)
  if (h < 24) return `${h}h ago`
  return `${Math.floor(h / 24)}d ago`
}

function Stat({ label, value, icon: Icon, children }) {
  return (
    <Card withBorder>
      <Group gap="sm" align="center">
        <ThemeIcon size={40} variant="light" color="blue">
          <Icon size={20} stroke={1.5} />
        </ThemeIcon>
        <div>
          <Text size="xs" c="dimmed" fw={700} tt="uppercase">
            {label}
          </Text>
          <Text size="xl" fw={700}>
            {value}
          </Text>
        </div>
      </Group>
      {children}
    </Card>
  )
}

const STATUS_COLORS = {
  ok: 'green',
  changed: 'blue',
  failed: 'red',
  unreachable: 'orange',
  skipped: 'gray',
  ignored: 'gray',
  rescued: 'teal',
  approved: 'green',
  rejected: 'red',
  pending: 'orange',
}

// Task statuses offered as quick filters on the run's task list. Statuses
// outside this list still appear in the table, they just have no toggle.
const TASK_STATUSES = ['ok', 'changed', 'failed', 'unreachable', 'skipped', 'ignored', 'rescued']

// All known statuses except skipped. Unknown statuses are added once the run's
// tasks arrive so they are visible by default too.
function defaultTaskStatuses(loadedStatuses = []) {
  return new Set([
    ...TASK_STATUSES.filter((status) => status !== 'skipped'),
    ...loadedStatuses.filter((status) => status && status !== 'skipped'),
  ])
}

function StatusBadge({ status }) {
  const color = STATUS_COLORS[status] || 'gray'
  return <Badge color={color} variant="light">{status || 'unknown'}</Badge>
}

// Run records expose a lifecycle state plus a success flag. Completed runs map
// to the same ok/failed labels used by host recaps; anything else stays visible
// as its state (queued, running, canceled).
function runState(run) {
  if (run?.state && run.state !== 'completed') return run.state
  if (run?.success === true) return 'ok'
  if (run?.success === false) return 'failed'
  return 'unknown'
}

function fmtDuration(ms) {
  const value = Number(ms)
  if (!Number.isFinite(value) || value <= 0) return '—'
  if (value < 1000) return `${value} ms`
  return `${(value / 1000).toFixed(2)} s`
}

// Host success rate of the latest run: green when every host succeeded,
// orange while at least 80% succeeded, red below that.
function hostStatusColor(ok, total) {
  if (total <= 0) return 'gray'
  if (ok >= total) return 'green'
  if (ok * 5 >= total * 4) return 'orange'
  return 'red'
}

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
  border: '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
  borderRadius: 'var(--mantine-radius-md)',
}

const CODE_LINE_HEIGHT = 1.6

// Inline task diff/error block. Preserves Ansible's formatting, scrolls long
// output independently, and does not stretch the tasks table.
const TASK_LOG_STYLE = {
  margin: 0,
  maxHeight: 220,
  overflow: 'auto',
  padding: 'var(--mantine-spacing-xs)',
  background: 'var(--mantine-color-default)',
  border: '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
  borderRadius: 'var(--mantine-radius-xs)',
  whiteSpace: 'pre-wrap',
  wordBreak: 'break-word',
  fontFamily: 'var(--mantine-font-family-monospace)',
  fontSize: 'var(--mantine-font-size-xs)',
}

// Prefer the file extension when one is available; otherwise guess from the
// content so raw fact strings and pasted snippets still get highlighted.
function detectCodeLanguage(code, path) {
  const ext = String(path ?? '').split('.').pop()?.toLowerCase()
  if (ext === 'yaml' || ext === 'yml') return 'yaml'
  if (ext === 'json') return 'json'
  if (ext === 'ini' || ext === 'cfg' || ext === 'conf') return 'ini'

  const text = String(code).trim()
  if (!text) return 'text'
  try { JSON.parse(text); return 'json' } catch { /* not JSON */ }
  if (/^\[[^\]]+\]\s*$/m.test(text)) return 'ini'
  if (/^---\s*$/m.test(text) || /^\s*(?:-\s+)?[\w."'-]+\s*:/m.test(text)) return 'yaml'
  return 'text'
}

// CodeView renders raw files (playbooks, inventories) and JSON facts with
// Prism line numbers. The same component covers both so facts get stable
// source line numbers rather than row numbers from a collapsible tree.
function CodeView({ code, language, path }) {
  const { colorScheme } = useMantineColorScheme()
  const theme = CODE_THEMES[colorScheme] ?? solarizedLight
  // Ignore a trailing newline: it would otherwise render as an extra,
  // empty numbered line in the highlighter.
  const text = String(code ?? '').replace(/\n+$/, '')
  const lang = language || detectCodeLanguage(text, path)

  return (
    <div className="code-view" style={{ ...CODE_PANEL_STYLE, background: theme.backgroundColor }}>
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

function parseFacts(facts) {
  if (facts === null || facts === undefined || facts === '') return null
  if (typeof facts === 'string') {
    try {
      return JSON.parse(facts)
    } catch {
      return facts
    }
  }
  return facts
}

// The dashboard has no stats endpoint to call: every number is counted from
// the project detail plus that project's hosts and playbooks lists.
function Dashboard({ data, onRefresh }) {
  const entries = data || []
  const allHosts = entries.flatMap((e) => e.hosts || [])
  const allPlaybooks = entries.flatMap((e) => e.playbooks || [])
  // A playbook whose latest run could not reach any of its hosts is a
  // problem state as far as the overview is concerned.
  const failed = allPlaybooks.filter((pb) => pb.last_status === 'failed' || pb.last_status === 'unreachable').length
  const lastRuns = allPlaybooks.map((pb) => pb.last_run_at).filter(Boolean).sort()
  const namesOf = (entry) => {
    const fromDetail = playbookNames(entry.detail)
    return fromDetail.length
      ? fromDetail
      : (entry.playbooks || []).map((pb) => pb.name).filter(Boolean)
  }
  const names = entries.flatMap(namesOf)

  return (
    <Stack gap="md">
      <div id="dash-overview">
        <SimpleGrid cols={{ base: 2, md: 4 }} gap="md">
          <Stat label="Hosts" value={allHosts.length} icon={IconServer} />
          <Stat label="Playbooks" value={allPlaybooks.length} icon={IconBook}>
            <Text size="xs" c="dimmed" mt="xs">{names.join(', ') || '—'}</Text>
          </Stat>
          <Stat label="Projects" value={entries.length} icon={IconServer}>
            <Text size="xs" c="dimmed" mt="xs">
              {entries.map((e) => e.project).join(', ') || '—'}
            </Text>
          </Stat>
          <Stat label="Failed playbooks" value={failed} icon={IconActivity}>
            <Text size="xs" c="dimmed" mt="xs">
              last run {fmtAgo(lastRuns[lastRuns.length - 1])}
            </Text>
          </Stat>
        </SimpleGrid>
      </div>

      <Card withBorder id="dash-projects">
        <Group justify="space-between" mb="sm">
          <Title order={4}>Projects</Title>
          {onRefresh && (
            <ActionIcon variant="subtle" color="gray" aria-label="Refresh projects" title="Refresh" onClick={onRefresh}>
              <IconRefresh size={16} />
            </ActionIcon>
          )}
        </Group>
        <Table>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Project</Table.Th>
              <Table.Th>Hosts</Table.Th>
              <Table.Th>Playbooks</Table.Th>
              <Table.Th>Configured playbooks</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {entries.map((e) => (
              <Table.Tr key={e.project}>
                <Table.Td>{e.project}</Table.Td>
                <Table.Td>{(e.hosts || []).length}</Table.Td>
                <Table.Td>{(e.playbooks || []).length}</Table.Td>
                <Table.Td>{namesOf(e).join(', ') || '—'}</Table.Td>
              </Table.Tr>
            ))}
            {entries.length === 0 && (
              <Table.Tr>
                <Table.Td colSpan={4}>No projects configured</Table.Td>
              </Table.Tr>
            )}
          </Table.Tbody>
        </Table>
      </Card>
    </Stack>
  )
}

function HostsTable({
  hosts, playbooks, playbook, onPlaybookChange, onHost,
  group, onGroupChange, groupOptions,
  match, onMatchChange, loadMore, hasMore, loading, loadingMore, listError, onRefresh,
}) {
  const [search, setSearch] = useState(match)

  useEffect(() => { setSearch(match) }, [match])
  const options = playbooks.map((pb) => pb.name).filter(Boolean)
  const optionsKey = options.join('\u0000')
  // last_runs ships with each host, so selecting a playbook no longer needs
  // one run-history request per row.
  const visible = hosts.filter((h) => !playbook || Boolean(
    h.last_runs?.[playbook] || h.last_run?.playbook === playbook,
  ))

  useEffect(() => {
    if (options.length === 0) return
    if (!playbook || !options.includes(playbook)) {
      onPlaybookChange(options[0], true)
    }
  }, [optionsKey, playbook, onPlaybookChange])

  return (
    <Card withBorder style={{ overflow: 'visible' }}>
      <Group justify="space-between" mb="md" wrap="wrap">
        <Group gap="xs" align="center" wrap="wrap">
          <Text component="label" htmlFor="hosts-playbook-select" size="sm" fw={500}>
            Playbook
          </Text>
          <NativeSelect
            id="hosts-playbook-select"
            aria-label="Playbook"
            data={options}
            value={playbook}
            onChange={(event) => onPlaybookChange(event.currentTarget.value)}
            disabled={options.length === 0}
            style={{ minWidth: 220 }}
          />
          {groupOptions.length > 0 && (
            <NativeSelect
              id="hosts-group-select"
              aria-label="Group"
              label="Group"
              data={groupOptions}
              value={group}
              onChange={(event) => onGroupChange(event.currentTarget.value)}
              clearable
              clearableLabel="All groups"
              searchable
              style={{ minWidth: 180 }}
            />
          )}
          {onRefresh && (
            <ActionIcon
              variant="subtle"
              color="gray"
              aria-label="Refresh hosts"
              title="Refresh"
              onClick={onRefresh}
            >
              <IconRefresh size={16} />
            </ActionIcon>
          )}
        </Group>
        <Input
          aria-label="Search hosts by name"
          placeholder="Search hosts by name"
          leftSection={<IconSearch size={14} />}
          value={search}
          onChange={(event) => {
            const value = event.currentTarget.value
            setSearch(value)
            onMatchChange(value)
          }}
          style={{ width: 220 }}
        />
      </Group>
      {listError && <Alert color="red" mb="sm" title="Could not load hosts">{listError}</Alert>}
      <Table>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Host</Table.Th>
            <Table.Th>IP</Table.Th>
            <Table.Th>Groups</Table.Th>
            <Table.Th>Status</Table.Th>
            <Table.Th>Last run</Table.Th>
            <Table.Th>Last change</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {visible.map((h) => (
            <Table.Tr key={h.name} onClick={() => onHost(h.name)} style={{ cursor: 'pointer' }}>
              <Table.Td>
                <Text fw="bold">{h.name}</Text>
              </Table.Td>
              <Table.Td>{h.ip || '—'}</Table.Td>
              <Table.Td>
                <Group gap={4} wrap="wrap">
                  {(h.groups || []).map((g) => (
                    <Badge key={g} size="xs" variant="subtle">{g}</Badge>
                  ))}
                </Group>
              </Table.Td>
              <Table.Td><StatusBadge status={h.last_status} /></Table.Td>
              <Table.Td>
                {fmtAgo(
                  (playbook ? h.last_runs?.[playbook] : null)?.started_at
                    || h.last_run?.started_at
                    || h.last_run_at,
                )}
              </Table.Td>
              <Table.Td>{h.last_change_at ? fmtAgo(h.last_change_at) : '—'}</Table.Td>
            </Table.Tr>
          ))}
          {visible.length === 0 && (
            <Table.Tr>
              <Table.Td colSpan={6}>
                {loading
                ? 'Loading hosts…'
                : options.length === 0
                  ? 'No playbooks configured for this project'
                  : search.trim()
                    ? `No hosts matching “${search.trim()}”`
                    : `No hosts have runs in ${playbook || 'this playbook'} yet`}
              </Table.Td>
            </Table.Tr>
          )}
        </Table.Tbody>
      </Table>
      {loadingMore && (
        <Group justify="center" py="sm">
          <Loader size="sm" aria-label="Loading more hosts" />
        </Group>
      )}
      <InfiniteScrollSentinel
        enabled={!loading}
        hasMore={hasMore}
        loading={loading || loadingMore}
        watch={hosts.length}
        onLoadMore={loadMore}
      />
    </Card>
  )
}

function PlaybooksView({
  project, playbooks, loading, hostHrefForPlaybook, runHref, onNavigate,
  match, onMatchChange, loadMore, hasMore, loadingMore, listError, onRefresh,
}) {
  const [selection, setSelection] = useState(null)
  const [file, setFile] = useState(null)
  const [fileError, setFileError] = useState(null)
  const [fileLoading, setFileLoading] = useState(false)
  const [busy, setBusy] = useState('')
  const [actionError, setActionError] = useState(null)
  const [notice, setNotice] = useState(null)
  const [search, setSearch] = useState(match)

  useEffect(() => { setSearch(match) }, [match])

  const openFile = (playbook, kind, label) =>
    setSelection({ playbook, kind, label })

  useEffect(() => {
    setSelection(null)
    setFile(null)
    setFileError(null)
    setActionError(null)
    setNotice(null)
  }, [project])

  const runPlaybook = async (playbook) => {
    setBusy(playbook)
    setActionError(null)
    setNotice(null)
    try {
      const result = await triggerRun(playbookPath(project, playbook, 'runs'))
      setNotice(`Run #${result.run_id} queued for ${playbook}`)
      onRefresh()
    } catch (err) {
      setActionError(err.message)
    } finally {
      setBusy('')
    }
  }

  useEffect(() => {
    setFile(null)
    setFileError(null)
    if (!selection || !project) {
      setFileLoading(false)
      return undefined
    }
    let active = true
    setFileLoading(true)
    ;(async () => {
      try {
        const res = await fetch(
          playbookFilePath(project, selection.playbook, selection.kind),
        )
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        const payload = await readJSON(res)
        if (!active) return
        setFile({
          path: payload?.path || selection.label,
          content: typeof payload?.content === 'string' ? payload.content : '',
        })
      } catch (err) {
        if (active) setFileError(err.message)
      } finally {
        if (active) setFileLoading(false)
      }
    })()
    return () => { active = false }
  }, [project, selection?.playbook, selection?.kind])

  const fileLink = (playbook, kind, label) => (
    <UnstyledButton onClick={() => openFile(playbook, kind, label)}>
      <Text
        size="sm"
        ff="monospace"
        c="blue"
        style={{ textDecoration: 'underline' }}
      >
        {label}
      </Text>
    </UnstyledButton>
  )

  return (
    <Card withBorder style={{ overflow: 'visible' }}>
      <Group justify="space-between" mb="sm" wrap="wrap">
        <Group gap="xs" align="center">
          <Title order={4}>Playbooks</Title>
          <ActionIcon
            variant="subtle"
            color="gray"
            aria-label="Refresh playbooks"
            title="Refresh"
            onClick={onRefresh}
          >
            <IconRefresh size={16} />
          </ActionIcon>
        </Group>
        <Group gap="sm" wrap="wrap">
          <Input
            aria-label="Search playbooks by name"
            placeholder="Search playbooks by name"
            leftSection={<IconSearch size={14} />}
            value={search}
            onChange={(event) => {
              const value = event.currentTarget.value
              setSearch(value)
              onMatchChange(value)
            }}
            style={{ width: 220 }}
          />
        </Group>
      </Group>
      {listError && (
        <Alert color="red" mb="sm" title="Could not load playbooks">{listError}</Alert>
      )}
      {actionError && (
        <Alert color="red" mb="sm" title="Could not trigger run">{actionError}</Alert>
      )}
      {notice && <Alert color="teal" mb="sm" title="Run queued">{notice}</Alert>}
      <Table>
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Playbook</Table.Th>
            <Table.Th>Path</Table.Th>
            <Table.Th>Inventory</Table.Th>
            <Table.Th>Status</Table.Th>
            <Table.Th>Last run</Table.Th>
            <Table.Th>Actions</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {playbooks.map((pb) => {
            const okHosts = pb.hosts - pb.failed_hosts - pb.unreachable_hosts
            return (
              <Table.Tr key={pb.name}>
                <Table.Td>
                  <Text
                    component={Link}
                    to={hostHrefForPlaybook(pb.name)}
                    onClick={onNavigate}
                    fw="semibold"
                    c="blue"
                  >
                    {pb.name}
                  </Text>
                </Table.Td>
                <Table.Td>
                  {pb.playbook ? fileLink(pb.name, 'playbook', pb.playbook) : '—'}
                </Table.Td>
                <Table.Td>
                  {pb.inventory ? fileLink(pb.name, 'inventory', pb.inventory) : '—'}
                </Table.Td>
                <Table.Td>
                  {pb.last_run_at ? (
                    (() => {
                      const unreachable = pb.last_status === 'unreachable'
                      const failed = pb.failed_hosts > 0 || unreachable
                      const color = unreachable ? 'red' : hostStatusColor(okHosts, pb.hosts)
                      const label = failed
                        ? `${okHosts} / ${pb.hosts} ${pb.hosts === 1 ? 'Host' : 'Hosts'}`
                        : `${okHosts} / ${pb.hosts} ${pb.hosts === 1 ? 'Host' : 'Hosts'} OK`
                      const title = unreachable
                        ? `${okHosts} of ${pb.hosts} hosts reachable`
                        : `${okHosts} of ${pb.hosts} hosts OK`
                      return (
                        <Badge color={color} variant="light" title={title}>
                          {label}
                        </Badge>
                      )
                    })()
                  ) : (
                    <Text size="xs" c="dimmed">never run</Text>
                  )}
                </Table.Td>
                <Table.Td>
                  {pb.last_run_at ? (
                    <Group gap="xs" wrap="nowrap">
                      {pb.last_run_id && (
                        <Text
                          component={Link}
                          to={runHref(pb.last_run_id, { playbook: pb.name })}
                          onClick={onNavigate}
                          size="xs"
                          c="blue"
                          title="View task details"
                        >
                          #{pb.last_run_id}
                        </Text>
                      )}
                      <Text size="xs" c="dimmed" title={fmtTime(pb.last_run_at)}>
                        {fmtAgo(pb.last_run_at)}
                      </Text>
                    </Group>
                  ) : '—'}
                </Table.Td>
                <Table.Td>
                  <Button
                    aria-label={`Run ${pb.name}`}
                    size="xs"
                    variant="light"
                    color="blue"
                    leftSection={<IconPlayerPlay size={13} />}
                    loading={busy === pb.name}
                    onClick={() => runPlaybook(pb.name)}
                  >
                    Run
                  </Button>
                </Table.Td>
              </Table.Tr>
            )
          })}
          {playbooks.length === 0 && (
            <Table.Tr>
              <Table.Td colSpan={6}>
                {loading
                  ? 'Loading playbooks…'
                  : search.trim()
                    ? `No playbooks matching “${search.trim()}”`
                    : 'No playbooks configured for this project'}
              </Table.Td>
            </Table.Tr>
          )}
        </Table.Tbody>
      </Table>
      {loadingMore && (
        <Group justify="center" py="sm">
          <Loader size="sm" aria-label="Loading more playbooks" />
        </Group>
      )}
      <InfiniteScrollSentinel
        enabled={!loading}
        hasMore={hasMore}
        loading={loading || loadingMore}
        watch={playbooks.length}
        onLoadMore={loadMore}
      />

      {selection && (
        <Card
          withBorder
          mt="md"
          style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
        >
          <Group justify="space-between" mb="sm" wrap="wrap">
            <Group gap="sm" wrap="wrap">
              <Title order={5}>{selection.label}</Title>
              <Text size="xs" c="dimmed">{selection.playbook}</Text>
            </Group>
            <Button variant="subtle" size="compact-sm" onClick={() => setSelection(null)}>
              Close
            </Button>
          </Group>
          {fileError && (
            <Alert color="red" mb="sm" title="Could not load file">{fileError}</Alert>
          )}
          {fileLoading
            ? <Loader size="sm" aria-label="Loading file" />
            : <CodeView code={file?.content ?? ''} path={file?.path ?? selection.label} />}
        </Card>
      )}
    </Card>
  )
}

// HostDetail reads runs from the playbook-scoped host URL. The playbook is an
// explicit selector because runs are no longer available through a global
// host endpoint. A host may be absent from the first playbook's inventory, so
// when the initial playbook has no runs we probe the other playbooks once and
// switch to the first one that has runs for this host. Per-task results live on
// the run detail screen linked from each row.
function HostDetail({ host, record, project, playbooks, runHref, onBack, initialPlaybook = '' }) {
  const [playbook, setPlaybook] = useState(initialPlaybook || '')
  const [runs, setRuns] = useState([])
  const [error, setError] = useState(null)
  const [manualPlaybook, setManualPlaybook] = useState(Boolean(initialPlaybook))
  const [autoChecked, setAutoChecked] = useState(false)
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState(null)
  const [notice, setNotice] = useState(null)
  const [refreshKey, setRefreshKey] = useState(0)
  const options = playbooks.map((pb) => pb.name).filter(Boolean)
  const optionsKey = options.join('\u0000')

  useEffect(() => {
    setPlaybook(initialPlaybook || '')
    setManualPlaybook(Boolean(initialPlaybook))
    setAutoChecked(false)
    setActionError(null)
    setNotice(null)
  }, [project, host, initialPlaybook])

  const runOnHost = async () => {
    setBusy(true)
    setActionError(null)
    setNotice(null)
    try {
      const result = await triggerRun(
        playbookHostPath(project, playbook, host, 'runs'),
      )
      setNotice(`Run #${result.run_id} queued on ${host}`)
      setRuns((current) => [{
        run_id: result.run_id, host, playbook, started_at: new Date().toISOString(),
        status: 'queued', ok: 0, changed: 0, failed: 0, unreachable: 0, skipped: 0,
      }, ...current])
      setRefreshKey((n) => n + 1)
    } catch (err) {
      setActionError(err.message)
    } finally {
      setBusy(false)
    }
  }

  useEffect(() => {
    if (initialPlaybook && options.includes(initialPlaybook)) {
      if (playbook !== initialPlaybook) {
        setManualPlaybook(true)
        setPlaybook(initialPlaybook)
      }
      return
    }
    if (!playbook && options.length > 0) setPlaybook(options[0])
  }, [optionsKey, playbook, initialPlaybook])

  useEffect(() => {
    setRuns([])
    setError(null)
    if (!project || !playbook) return undefined
    let active = true
    const hasRuns = (name) => Boolean(
      record?.last_runs?.[name] || record?.last_run?.playbook === name,
    )
    const refresh = async () => {
      try {
        const res = await fetch(
          playbookHostPath(project, playbook, host, `runs?limit=10`),
        )
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        const data = asArray(await readJSON(res))
        if (!active) return
        if (data.length === 0 && !manualPlaybook && !autoChecked && options.length > 1) {
          let found = ''
          for (const name of options) {
            if (name === playbook) continue
            if (!active) return
            if (await hasRuns(name)) {
              found = name
              break
            }
          }
          if (!active) return
          setAutoChecked(true)
          if (found) {
            setPlaybook(found)
            return
          }
        }
        setRuns(data)
        setError(null)
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    refresh()
    return () => { active = false }
  }, [project, playbook, host, manualPlaybook, autoChecked, optionsKey, refreshKey])

  const facts = parseFacts(record?.facts)
  const factsEmpty = facts === null
    || (typeof facts === 'object' && Object.keys(facts).length === 0)
  const factsCode = typeof facts === 'string' ? facts : JSON.stringify(facts, null, 2)

  return (
    <Stack gap="md" h="100%" style={{ minHeight: 0 }}>
      <Card withBorder>
        <Group justify="space-between">
          <Group gap="sm" align="center">
            <Text fw="bold">{host}</Text>
            <Text size="xs" c="dimmed">{project}</Text>
            {runs[0] && (
              <>
                <StatusBadge status={runs[0].status} />
                <Text size="xs" c="dimmed">last run {fmtAgo(runs[0].started_at)}</Text>
              </>
            )}
          </Group>
          <Text size="sm" c="dimmed" onClick={onBack} style={{ cursor: 'pointer' }}>
            ← back to hosts
          </Text>
        </Group>
      </Card>

      <Tabs
        defaultValue="runs"
        variant="outline"
        radius="md"
        style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
      >
        <Tabs.List>
          <Tabs.Tab value="runs">Playbook Runs</Tabs.Tab>
          <Tabs.Tab value="facts">Ansible Facts</Tabs.Tab>
        </Tabs.List>

        <Tabs.Panel value="runs" pt="md">
          <Card withBorder>
            <Group justify="space-between" mb="sm" wrap="wrap">
              <Group gap="xs" align="center" wrap="wrap">
                <Title order={5}>Playbook runs</Title>
                <ActionIcon
                  variant="subtle"
                  color="gray"
                  aria-label="Refresh host runs"
                  title="Refresh"
                  onClick={() => setRefreshKey((n) => n + 1)}
                >
                  <IconRefresh size={16} />
                </ActionIcon>
              </Group>
              <Button
                aria-label={`Run ${playbook} on ${host}`}
                size="sm"
                variant="light"
                color="blue"
                leftSection={<IconPlayerPlay size={14} />}
                loading={busy}
                disabled={!playbook}
                onClick={runOnHost}
              >
                Run on this host
              </Button>
            </Group>
            {error && <Alert color="red" mb="sm" title="Could not load runs">{error}</Alert>}
            {actionError && (
              <Alert color="red" mb="sm" title="Could not trigger run">{actionError}</Alert>
            )}
            {notice && <Alert color="teal" mb="sm" title="Run queued">{notice}</Alert>}
            <Table>
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Run</Table.Th>
                  <Table.Th>Started</Table.Th>
                  <Table.Th>Status</Table.Th>
                  <Table.Th>ok</Table.Th>
                  <Table.Th>changed</Table.Th>
                  <Table.Th>failed</Table.Th>
                  <Table.Th>unreachable</Table.Th>
                  <Table.Th>skipped</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {runs.map((r) => (
                  <Table.Tr key={r.run_id}>
                    <Table.Td>
                      <Text
                        component={Link}
                        to={runHref(r.run_id, { playbook, host })}
                        c="blue"
                        fw="semibold"
                        title="View tasks for this run"
                      >
                        #{r.run_id}
                      </Text>
                    </Table.Td>
                    <Table.Td>{fmtTime(r.started_at)}</Table.Td>
                    <Table.Td><StatusBadge status={r.status} /></Table.Td>
                    <Table.Td>{r.ok}</Table.Td>
                    <Table.Td>{r.changed}</Table.Td>
                    <Table.Td>
                      <Text component="span" c={r.failed > 0 ? 'red' : 'inherit'}>{r.failed}</Text>
                    </Table.Td>
                    <Table.Td>
                      <Text component="span" c={r.unreachable > 0 ? 'orange' : 'inherit'}>{r.unreachable}</Text>
                    </Table.Td>
                    <Table.Td>{r.skipped}</Table.Td>
                  </Table.Tr>
                ))}
                {runs.length === 0 && (
                  <Table.Tr>
                    <Table.Td colSpan={8}>
                      {options.length === 0
                        ? 'No playbooks configured for this project'
                        : `No runs recorded for this host in ${playbook || 'this playbook'} yet`}
                    </Table.Td>
                  </Table.Tr>
                )}
              </Table.Tbody>
            </Table>
          </Card>
        </Tabs.Panel>

        <Tabs.Panel value="facts" pt="md" style={{ flex: 1, minHeight: 0 }}>
          <Card
            withBorder
            style={{ height: '100%', minHeight: 0, display: 'flex', flexDirection: 'column' }}
          >
            {!factsEmpty
              ? <CodeView code={factsCode} language="json" />
              : <Text size="sm" c="dimmed">No Ansible facts recorded for this host</Text>}
          </Card>
        </Tabs.Panel>
      </Tabs>
    </Stack>
  )
}

// RunDetail shows one scoped run: aggregate metadata and every per-task result
// embedded in the run detail response. Tasks are filterable by status and
// expand in place to show their captured diff/error. The same screen handles
// playbook and host links; the host variant uses the host-scoped URLs.
function RunDetail({ runID, project, playbook, host, loading, onBack }) {
  const [run, setRun] = useState(null)
  const [tasks, setTasks] = useState([])
  const [error, setError] = useState(null)
  // Inclusion-style filter: only the statuses in this set are shown. Skipped
  // tasks are hidden by default; "All" adds them back.
  const [statusFilter, setStatusFilter] = useState(() => defaultTaskStatuses())
  const [expandedID, setExpandedID] = useState(null)
  const scope = playbook || ''

  useEffect(() => {
    setRun(null)
    setTasks([])
    setError(null)
    setStatusFilter(defaultTaskStatuses())
    setExpandedID(null)
    if (loading || !project || !scope || !runID) return undefined
    let active = true

    const readRunResponse = async (res) => {
      if (res.status === 404) return { missing: true }
      if (!res.ok) return { failure: (await requestError(res)).message }
      return readJSON(res)
    }
    const refresh = async () => {
      try {
        // The detail endpoint carries every task result for the run (already
        // scoped to the host in host URLs), so there is no paged task list or
        // "load more" step here.
        const detail = await readRunResponse(await fetch(runApiPath(project, scope, host, runID)))
        if (!active) return
        if (detail?.missing) {
          setError('Run not found')
          return
        }
        if (detail?.failure) {
          setError(detail.failure)
          return
        }
        const loadedTasks = asArray(detail?.tasks)
        setRun(detail)
        setTasks(loadedTasks)
        setStatusFilter(defaultTaskStatuses(loadedTasks.map((task) => task.status || 'unknown')))
        setError(null)
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    refresh()
    return () => { active = false }
  }, [project, scope, host, runID, loading])

  if (loading) return <Center py="xl"><Loader /></Center>
  if (error && !run) {
    return <Alert color="red" title="Could not load run">{error}</Alert>
  }
  if (!run) return <Center py="xl"><Loader /></Center>

  const state = runState(run)
  const okHosts = Number(run.hosts || 0) - Number(run.failed_hosts || 0) - Number(run.unreachable_hosts || 0)

  // Count every loaded task, including statuses outside TASK_STATUSES, so the
  // "All" button and the row counter describe the full task list.
  const statusCounts = tasks.reduce((acc, task) => {
    const status = task.status || 'unknown'
    acc[status] = (acc[status] || 0) + 1
    return acc
  }, {})
  const visibleTasks = tasks.filter((task) => statusFilter.has(task.status || 'unknown'))
  const loadedStatuses = Object.keys(statusCounts)
  const defaults = defaultTaskStatuses(loadedStatuses)
  const sameSet = (left, right) => left.size === right.size && [...left].every((s) => right.has(s))
  const allSelected = sameSet(statusFilter, new Set(loadedStatuses))

  const toggleStatus = (status) => setStatusFilter((current) => {
    // From either broad starting point, the first click isolates one status;
    // later clicks add/remove it inclusion-style. This keeps "click ok" and
    // "click ok + skipped" meaningful with skipped hidden by default.
    if (sameSet(current, defaults) || sameSet(current, new Set(loadedStatuses))) {
      return new Set([status])
    }
    const next = new Set(current)
    if (next.has(status)) next.delete(status)
    else next.add(status)
    return next
  })
  const toggleExpanded = (id) => setExpandedID((current) => (current === id ? null : id))

  return (
    <Stack gap="md" h="100%" style={{ minHeight: 0 }}>
      <Card withBorder>
        <Group justify="space-between" wrap="wrap">
          <Group gap="sm" wrap="wrap">
            <Title order={4}>Run #{run.id}</Title>
            <StatusBadge status={state} />
            <Badge variant="light">{run.playbook || scope}</Badge>
            {host && <Badge variant="subtle">{host}</Badge>}
            {run.check && <Badge variant="light" color="blue">check</Badge>}
          </Group>
          <Text size="sm" c="dimmed" onClick={onBack} style={{ cursor: 'pointer' }}>
            {host ? '← back to host' : '← back to playbooks'}
          </Text>
        </Group>
        <Group gap="xl" mt="md" wrap="wrap">
          <Text size="sm">Started: {fmtTime(run.started_at)}</Text>
          <Text size="sm">Duration: {fmtDuration(run.duration_ms)}</Text>
          <Text size="sm">Exit code: {run.exit_code ?? '—'}</Text>
          <Text size="sm">Hosts OK: {okHosts} / {run.hosts || 0}</Text>
          {run.comment && <Text size="sm">Comment: {run.comment}</Text>}
          {run.limit && <Text size="sm">Limit: {run.limit}</Text>}
        </Group>
      </Card>

      {error && <Alert color="red" title="Could not refresh run">{error}</Alert>}

      <Card
        withBorder
        style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
      >
        <Group justify="space-between" mb="xs">
          <Title order={5}>Tasks</Title>
          <Text size="xs" c="dimmed">
            {visibleTasks.length === tasks.length
              ? `${tasks.length} shown`
              : `${visibleTasks.length} of ${tasks.length} shown`}
          </Text>
        </Group>
        <Group gap="xs" mb="sm">
          <Button
            size="compact-xs"
            variant={allSelected ? 'filled' : 'light'}
            color="gray"
            onClick={() => setStatusFilter(new Set(Object.keys(statusCounts)))}
          >
            All ({tasks.length})
          </Button>
          {TASK_STATUSES.map((status) => (
            <Button
              key={status}
              size="compact-xs"
              variant={statusCounts[status] && statusFilter.has(status) ? 'filled' : 'light'}
              color={STATUS_COLORS[status] || 'gray'}
              disabled={!statusCounts[status]}
              onClick={() => toggleStatus(status)}
            >
              {status} ({statusCounts[status] || 0})
            </Button>
          ))}
        </Group>
        <div
          style={{
            flex: 1,
            minHeight: 0,
            maxHeight: '65vh',
            overflow: 'auto',
            border: '1px solid light-dark(var(--mantine-color-gray-3), var(--mantine-color-dark-4))',
            borderRadius: 'var(--mantine-radius-sm)',
          }}
        >
          <Table>
            <Table.Thead style={{ position: 'sticky', top: 0, zIndex: 1, backgroundColor: 'var(--mantine-color-body)' }}>
              <Table.Tr>
                <Table.Th>Host</Table.Th>
                <Table.Th>Task</Table.Th>
                <Table.Th>Status</Table.Th>
                <Table.Th>Finished</Table.Th>
                <Table.Th>Details</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {visibleTasks.map((task) => {
                const expanded = expandedID === task.id
                return (
                  <Fragment key={task.id}>
                    <Table.Tr
                      onClick={() => toggleExpanded(task.id)}
                      style={{ cursor: 'pointer' }}
                    >
                      <Table.Td>{task.host || '—'}</Table.Td>
                      <Table.Td>{task.task || '—'}</Table.Td>
                      <Table.Td><StatusBadge status={task.status} /></Table.Td>
                      <Table.Td>{fmtTime(task.finished_at)}</Table.Td>
                      <Table.Td>
                        <Button
                          size="compact-xs"
                          variant="subtle"
                          onClick={(event) => {
                            event.stopPropagation()
                            toggleExpanded(task.id)
                          }}
                        >
                          {expanded ? 'Hide' : 'Show'}
                        </Button>
                      </Table.Td>
                    </Table.Tr>
                    {expanded && (
                      <Table.Tr>
                        <Table.Td colSpan={5} p={0}>
                          <Stack gap="xs" p="sm" style={{ background: 'var(--mantine-color-default)' }}>
                            {task.diff && (
                              <div>
                                <Text size="xs" fw={600} mb={4}>Diff</Text>
                                <pre style={TASK_LOG_STYLE}>{task.diff}</pre>
                              </div>
                            )}
                            {task.error && (
                              <div>
                                <Text size="xs" fw={600} mb={4} c="red">Error</Text>
                                <pre style={TASK_LOG_STYLE}>{task.error}</pre>
                              </div>
                            )}
                            {!task.diff && !task.error && (
                              <Text size="sm" c="dimmed">No diff or error was captured for this task.</Text>
                            )}
                          </Stack>
                        </Table.Td>
                      </Table.Tr>
                    )}
                  </Fragment>
                )
              })}
              {visibleTasks.length === 0 && (
                <Table.Tr>
                  <Table.Td colSpan={5}>
                    {tasks.length === 0
                      ? (state === 'queued'
                          ? 'Waiting for the run to start; tasks appear when Ansible finishes.'
                          : 'No per-task results were recorded for this run.')
                      : 'No tasks match the selected filters.'}
                  </Table.Td>
                </Table.Tr>
              )}
            </Table.Tbody>
          </Table>
        </div>
      </Card>

    </Stack>
  )
}

// SSHView is project-scoped and has two tabs: the private keys used to
// dial the project's hosts (stored and deleted here), and the host keys
// awaiting an approve/reject decision (listed here, decided with a JSON Patch
// on /hosts/:host).
function SSHView({ project }) {
  return (
    <Stack gap="md">
      <Tabs
        defaultValue="keys"
        variant="outline"
        radius="md"
        style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}
      >
        <Tabs.List>
          <Tabs.Tab value="keys">SSH keys</Tabs.Tab>
          <Tabs.Tab value="hostkeys">Host keys</Tabs.Tab>
        </Tabs.List>
        <Tabs.Panel value="keys" pt="md">
          <SSHKeysTab project={project} />
        </Tabs.Panel>
        <Tabs.Panel value="hostkeys" pt="md">
          <HostKeysTab project={project} />
        </Tabs.Panel>
      </Tabs>
    </Stack>
  )
}

// SSHKeysTab stores and deletes the project's private SSH keys. The API
// returns names and fingerprints only; the key material is never sent back.
function SSHKeysTab({ project }) {
  const [keys, setKeys] = useState(null)
  const [error, setError] = useState(null)
  const [name, setName] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [material, setMaterial] = useState('')
  const [formError, setFormError] = useState(null)
  const [busy, setBusy] = useState(null) // 'create' or the name being deleted
  const [refresh, setRefresh] = useState(0)

  useEffect(() => {
    setKeys(null)
    setError(null)
    if (!project) return undefined
    let active = true
    const load = async () => {
      try {
        const res = await fetch(projectPath(project, 'ssh-keys'))
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        if (active) {
          setKeys(asArray(await readJSON(res)))
          setError(null)
        }
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [project, refresh])

  const create = async (event) => {
    event.preventDefault()
    setFormError(null)
    setBusy('create')
    try {
      const body = { name: name.trim(), private_key: material }
      if (passphrase) body.passphrase = passphrase
      const res = await fetch(projectPath(project, 'ssh-keys'), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      })
      if (!res.ok) throw await requestError(res)
      setName('')
      setPassphrase('')
      setMaterial('')
      setRefresh((n) => n + 1)
    } catch (err) {
      setFormError(err.message)
    } finally {
      setBusy(null)
    }
  }

  const remove = async (keyName) => {
    setFormError(null)
    setBusy(keyName)
    try {
      const res = await fetch(
        projectPath(project, `ssh-keys/${encodeURIComponent(keyName)}`),
        { method: 'DELETE' },
      )
      if (!res.ok) throw await requestError(res)
      setRefresh((n) => n + 1)
    } catch (err) {
      setFormError(err.message)
    } finally {
      setBusy(null)
    }
  }

  return (
    <Stack gap="md">
      <Card withBorder>
        <Title order={5} mb="sm">Stored keys</Title>
        {error && <Alert color="red" title="API unavailable">{error}</Alert>}
        <Table mt={error ? 'sm' : undefined}>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Name</Table.Th>
              <Table.Th>Fingerprint</Table.Th>
              <Table.Th>Actions</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {keys === null && (
              <Table.Tr>
                <Table.Td colSpan={3}>
                  <Center py="md"><Loader size="sm" /></Center>
                </Table.Td>
              </Table.Tr>
            )}
            {keys !== null && keys.map((key) => (
              <Table.Tr key={key.name}>
                <Table.Td><Code>{key.name}</Code></Table.Td>
                <Table.Td>
                  <Text size="xs" ff="monospace">{key.fingerprint || '—'}</Text>
                </Table.Td>
                <Table.Td>
                  <Button
                    size="xs"
                    color="red"
                    variant="light"
                    loading={busy === key.name}
                    onClick={() => remove(key.name)}
                  >
                    Delete
                  </Button>
                </Table.Td>
              </Table.Tr>
            ))}
            {keys !== null && keys.length === 0 && !error && (
              <Table.Tr>
                <Table.Td colSpan={3}>
                  No SSH private keys stored for this project.
                </Table.Td>
              </Table.Tr>
            )}
          </Table.Tbody>
        </Table>
      </Card>
      <Card withBorder>
        <Title order={5} mb="sm">Store a key</Title>
        <form onSubmit={create}>
          <Stack gap="sm">
            {formError && <Alert color="red" title="Could not store or delete the key">{formError}</Alert>}
            <Group align="flex-end" gap="md" wrap="wrap">
              <Input
                aria-label="Key name"
                label="Name"
                placeholder="deploy"
                value={name}
                onChange={(event) => setName(event.currentTarget.value)}
                autoComplete="off"
                name="ssh-key-name"
                style={{ minWidth: 200 }}
              />
              <PasswordInput
                aria-label="Key passphrase"
                label="Passphrase (optional)"
                value={passphrase}
                onChange={(event) => setPassphrase(event.currentTarget.value)}
                autoComplete="new-password"
                name="ssh-key-passphrase"
                style={{ minWidth: 200 }}
              />
            </Group>
            <Textarea
              aria-label="Private key material"
              label="Private key"
              placeholder={'-----BEGIN OPENSSH PRIVATE KEY-----'}
              value={material}
              onChange={(event) => setMaterial(event.currentTarget.value)}
              autosize
              minRows={4}
              ff="monospace"
            />
            <Group>
              <Button type="submit" loading={busy === 'create'} disabled={!name.trim() || !material.trim()}>
                Store key
              </Button>
            </Group>
          </Stack>
        </form>
      </Card>
    </Stack>
  )
}

// HostKeysTab lists the project's host keys that still await a trust
// decision and approves or rejects them. A decided key leaves the list:
// approved keys are trusted, rejected ones are discarded, so the tab reloads
// the list after every decision instead of patching the row in place.
function HostKeysTab({ project }) {
  const [keys, setKeys] = useState(null)
  const [error, setError] = useState(null)
  const [actionError, setActionError] = useState(null)
  const [busy, setBusy] = useState(null)
  const [refresh, setRefresh] = useState(0)

  useEffect(() => {
    setKeys(null)
    setError(null)
    if (!project) return undefined
    let active = true
    const load = async () => {
      try {
        const res = await fetch(projectPath(project, 'hostkeys'))
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        if (active) {
          setKeys(asArray(await readJSON(res)))
          setError(null)
        }
      } catch (err) {
        if (active) setError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [project, refresh])

  const decide = async (status, key) => {
    setActionError(null)
    setBusy(`${status}|${key.host}`)
    try {
      const patch = [{ op: 'replace', path: '/status', value: status }]
      if (status === 'approved' && key.fingerprint) {
        patch.push({ op: 'replace', path: '/fingerprint', value: key.fingerprint })
      }
      const res = await fetch(
        projectPath(project, `hosts/${encodeURIComponent(key.host)}`),
        {
          method: 'PATCH',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(patch),
        },
      )
      if (!res.ok) throw await requestError(res)
      setRefresh((n) => n + 1)
    } catch (err) {
      setActionError(err.message)
    } finally {
      setBusy(null)
    }
  }

  return (
    <Card withBorder>
      <Group gap="sm" align="center" mb="xs">
        <Title order={5}>Awaiting a decision</Title>
        {keys !== null && keys.length > 0 && <Badge color="orange" variant="light">{keys.length}</Badge>}
      </Group>
      <Text size="xs" c="dimmed" mb="sm">
        Unknown or changed SSH host keys are held here until you approve or
        reject them for this project.
      </Text>
      {error && <Alert color="red" title="API unavailable">{error}</Alert>}
      {actionError && <Alert color="red" title="Could not update the host key">{actionError}</Alert>}
      <Table mt="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>Host</Table.Th>
            <Table.Th>Fingerprint / key</Table.Th>
            <Table.Th>First seen</Table.Th>
            <Table.Th>Status</Table.Th>
            <Table.Th>Actions</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {keys === null && (
            <Table.Tr>
              <Table.Td colSpan={5}>
                <Center py="md"><Loader size="sm" /></Center>
              </Table.Td>
            </Table.Tr>
          )}
          {keys !== null && keys.map((key) => (
            <Table.Tr key={key.host}>
              <Table.Td>{key.host}</Table.Td>
              <Table.Td>
                <Stack gap={2}>
                  <Text size="xs" ff="monospace">{key.fingerprint}</Text>
                  {key.public_key && (
                    <Text size="xs" c="dimmed" ff="monospace" style={{ wordBreak: 'break-all' }}>
                      {key.public_key.trim()}
                    </Text>
                  )}
                </Stack>
              </Table.Td>
              <Table.Td>{fmtTime(key.first_seen)}</Table.Td>
              <Table.Td><StatusBadge status={key.status || 'pending'} /></Table.Td>
              <Table.Td>
                <Group gap="xs" wrap="nowrap">
                  <Button
                    size="xs"
                    color="green"
                    variant="light"
                    loading={busy === `approved|${key.host}`}
                    onClick={() => decide('approved', key)}
                  >
                    Approve
                  </Button>
                  <Button
                    size="xs"
                    color="red"
                    variant="light"
                    loading={busy === `rejected|${key.host}`}
                    onClick={() => decide('rejected', key)}
                  >
                    Reject
                  </Button>
                </Group>
              </Table.Td>
            </Table.Tr>
          ))}
          {keys !== null && keys.length === 0 && !error && (
            <Table.Tr>
              <Table.Td colSpan={5}>
                No host keys awaiting a decision for this project.
              </Table.Td>
            </Table.Tr>
          )}
        </Table.Tbody>
      </Table>
    </Card>
  )
}

// TokensView is project-scoped: there is no global token list anymore.
function TokensView({ project }) {
  const [tokens, setTokens] = useState(null)
  const [loadError, setLoadError] = useState(null)
  const [name, setName] = useState('')
  const [ttlHours, setTtlHours] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState(null)
  const [created, setCreated] = useState(null)

  const refresh = useCallback(async () => {
    if (!project) return
    try {
      setTokens(asArray(await fetchTokens(project)))
      setLoadError(null)
    } catch (err) {
      setLoadError(err.message)
    }
  }, [project])

  useEffect(() => {
    setTokens(null)
    setCreated(null)
    refresh()
  }, [refresh])

  const create = async (e) => {
    e.preventDefault()
    const trimmed = name.trim()
    if (!trimmed || busy) return
    setBusy(true)
    setError(null)
    try {
      setCreated(await createToken(project, trimmed, Number(ttlHours) || 0))
      setName('')
      setTtlHours('')
      await refresh()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  const remove = async (t) => {
    setError(null)
    try {
      await removeToken(project, t.name)
      if (created && created.token && created.token.name === t.name) setCreated(null)
      await refresh()
    } catch (err) {
      setError(err.message)
    }
  }

  if (!project) {
    return (
      <Alert color="gray" title="No project selected">
        Select a project to manage its API tokens.
      </Alert>
    )
  }

  if (tokens === null && loadError) {
    return (
      <Alert color="gray" title="Token management is unavailable">
        {loadError}
      </Alert>
    )
  }

  return (
    <Stack gap="md">
      <Card withBorder>
        <Group justify="space-between" mb="xs">
          <Title order={4}>Your API tokens</Title>
          <Text size="xs" c="dimmed">{project}</Text>
        </Group>
        <Text size="sm" c="dimmed" mb="md">
          A token authenticates <Code>/api/v1</Code> requests as your account
          for this project. Send it as <Code>Authorization: Bearer st_…</Code>
          {' '}or as an <Code>X-Strangle-Token</Code> header.
        </Text>
        <form onSubmit={create}>
          <Group align="flex-end" gap="sm">
            <Input
              label="Name"
              placeholder="e.g. ci, laptop"
              value={name}
              onChange={(e) => setName(e.target.value)}
              style={{ maxWidth: 260 }}
            />
            <Input
              label="Lifetime (hours, optional)"
              type="number"
              min="0"
              placeholder="no expiry"
              value={ttlHours}
              onChange={(e) => setTtlHours(e.target.value)}
              style={{ maxWidth: 200 }}
            />
            <Button type="submit" leftSection={<IconKey size={14} />} disabled={busy || !name.trim()}>
              {busy ? 'Creating…' : 'Create token'}
            </Button>
          </Group>
        </form>
      </Card>

      {created && (
        <Alert color="teal" title={`Token ${created.token?.name || ''} created`} icon={<IconKey size={16} />}>
          <Group align="flex-start" gap="sm">
            <Text size="sm">
              Copy the token now — it is shown exactly once and can never be
              recovered:
            </Text>
            <Code copyable>{created.raw}</Code>
          </Group>
        </Alert>
      )}

      {error && <Alert color="red" title="Token request failed">{error}</Alert>}

      <Card withBorder>
        <Table>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Name</Table.Th>
              <Table.Th>Prefix</Table.Th>
              <Table.Th>Created</Table.Th>
              <Table.Th>Expires</Table.Th>
              <Table.Th>Last used</Table.Th>
              <Table.Th></Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {(tokens || []).map((t) => (
              <Table.Tr key={t.name}>
                <Table.Td>{t.name}</Table.Td>
                <Table.Td>
                  <Text size="sm" ff="monospace">{t.prefix}…</Text>
                </Table.Td>
                <Table.Td>
                  <Text size="sm" c="dimmed">{fmtTime(t.created_at)}</Text>
                </Table.Td>
                <Table.Td>
                  <Text size="sm" c="dimmed">{t.expires_at ? fmtTime(t.expires_at) : 'never'}</Text>
                </Table.Td>
                <Table.Td>
                  <Text size="sm" c="dimmed">
                    {t.last_used_at ? `last used ${fmtAgo(t.last_used_at)}` : 'never used'}
                  </Text>
                </Table.Td>
                <Table.Td>
                  <Button size="xs" variant="light" color="red" onClick={() => remove(t)}>
                    Revoke
                  </Button>
                </Table.Td>
              </Table.Tr>
            ))}
            {(tokens || []).length === 0 && (
              <Table.Tr>
                <Table.Td colSpan={6}>
                  <Text size="sm" c="dimmed">No tokens yet — create one above.</Text>
                </Table.Td>
              </Table.Tr>
            )}
          </Table.Tbody>
        </Table>
      </Card>
    </Stack>
  )
}

// SecretsView is project-scoped: it stores, rotates and deletes the secret
// values that playbooks reference through the `secrets:` list in strangle.yml.
// A value is shown exactly once, on creation and on rotation, and again only
// through the explicit export below; the list never carries values.
function SecretsView({ project }) {
  const [secrets, setSecrets] = useState(null)
  const [loadError, setLoadError] = useState(null)
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [busy, setBusy] = useState(null) // 'create' | 'export' | a rotated name
  const [error, setError] = useState(null)
  const [created, setCreated] = useState(null) // { name, value }
  const [rotateTarget, setRotateTarget] = useState(null) // { name, value }
  const [exported, setExported] = useState(null) // { project, secrets }
  const [refresh, setRefresh] = useState(0)

  const base = project ? projectPath(project, 'secrets') : null

  useEffect(() => {
    setSecrets(null)
    setCreated(null)
    setExported(null)
    if (!base) return undefined
    let active = true
    const load = async () => {
      try {
        const res = await fetch(base)
        if (!res.ok) throw new Error(`HTTP ${res.status}`)
        if (active) {
          setSecrets(asArray(await readJSON(res)))
          setLoadError(null)
        }
      } catch (err) {
        if (active) setLoadError(err.message)
      }
    }
    load()
    return () => { active = false }
  }, [base, refresh])

  const create = async (event) => {
    event.preventDefault()
    if (!base || busy) return
    setBusy('create')
    setError(null)
    try {
      const res = await fetch(base, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name: name.trim(), value }),
      })
      if (!res.ok) throw await requestError(res)
      setCreated(await readJSON(res))
      setName('')
      setValue('')
      setRefresh((n) => n + 1)
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(null)
    }
  }

  const rotate = async (event) => {
    event.preventDefault()
    if (!base || !rotateTarget || busy) return
    setBusy(rotateTarget.name)
    setError(null)
    try {
      const res = await fetch(
        `${base}/${encodeURIComponent(rotateTarget.name)}`,
        {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name: rotateTarget.name, value: rotateTarget.value }),
        },
      )
      if (!res.ok) throw await requestError(res)
      setCreated(await readJSON(res))
      setRotateTarget(null)
      setRefresh((n) => n + 1)
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(null)
    }
  }

  const remove = async (secretName) => {
    if (!base || busy) return
    setBusy(secretName)
    setError(null)
    try {
      const res = await fetch(`${base}/${encodeURIComponent(secretName)}`, {
        method: 'DELETE',
      })
      if (!res.ok) throw await requestError(res)
      if (created && created.name === secretName) setCreated(null)
      setRefresh((n) => n + 1)
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(null)
    }
  }

  const exportAll = async () => {
    if (!base || busy) return
    setBusy('export')
    setError(null)
    try {
      const res = await fetch(`${base}/export`)
      if (!res.ok) throw await requestError(res)
      setExported(await readJSON(res))
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(null)
    }
  }

  if (!project) {
    return (
      <Alert color="gray" title="No project selected">
        Select a project to manage its secrets.
      </Alert>
    )
  }

  return (
    <Stack gap="md">
      <Card withBorder>
        <Title order={5} mb="sm">Store a secret</Title>
        <form onSubmit={create}>
          <Stack gap="sm">
            {error && (
              <Alert color="red" title="Request failed">{error}</Alert>
            )}
            <Group align="flex-end" gap="md" wrap="wrap">
              <Input
                aria-label="Secret name"
                label="Name"
                placeholder="db_creds"
                value={name}
                onChange={(event) => setName(event.currentTarget.value)}
                autoComplete="off"
                name="secret-name"
                style={{ minWidth: 200 }}
              />
              <PasswordInput
                aria-label="Secret value"
                label="Value"
                placeholder="a string, or a JSON object or list"
                value={value}
                onChange={(event) => setValue(event.currentTarget.value)}
                autoComplete="new-password"
                name="secret-value"
                style={{ minWidth: 320, flex: 1 }}
              />
              <Button type="submit" loading={busy === 'create'} disabled={!name.trim() || !value || busy}>
                Store
              </Button>
            </Group>
          </Stack>
        </form>
      </Card>

      {created && (
        <Alert color="teal" title={`Secret ${created.name} stored`} icon={<IconLock size={16} />}>
          <Group align="flex-start" gap="sm">
            <Text size="sm">
              Copy the value now — it is shown exactly once and can never be
              recovered except through the export below:
            </Text>
            <Code copyable>{created.value}</Code>
          </Group>
        </Alert>
      )}

      <Card withBorder>
        <Title order={5} mb="sm">Stored secrets</Title>
        {loadError && <Alert color="red" title="API unavailable">{loadError}</Alert>}
        <Table mt={loadError ? 'sm' : undefined}>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Name</Table.Th>
              <Table.Th>Updated</Table.Th>
              <Table.Th>Actions</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {secrets === null && (
              <Table.Tr>
                <Table.Td colSpan={3}>
                  <Center py="md"><Loader size="sm" /></Center>
                </Table.Td>
              </Table.Tr>
            )}
            {secrets !== null && secrets.map((secret) => (
              <Table.Tr key={secret.name}>
                <Table.Td><Code>{secret.name}</Code></Table.Td>
                <Table.Td>
                  <Text size="sm" c="dimmed">{fmtTime(secret.updated_at)}</Text>
                </Table.Td>
                <Table.Td>
                  <Group gap="xs">
                    <Button
                      size="xs"
                      variant="light"
                      color="indigo"
                      loading={!!rotateTarget && rotateTarget.name === secret.name && busy === secret.name}
                      disabled={busy !== null}
                      onClick={() => setRotateTarget({ name: secret.name, value: '' })}
                    >
                      Rotate
                    </Button>
                    <Button
                      size="xs"
                      variant="light"
                      color="red"
                      loading={!rotateTarget && busy === secret.name}
                      disabled={busy !== null}
                      onClick={() => remove(secret.name)}
                    >
                      Delete
                    </Button>
                  </Group>
                </Table.Td>
              </Table.Tr>
            ))}
            {secrets !== null && secrets.length === 0 && !loadError && (
              <Table.Tr>
                <Table.Td colSpan={3}>
                  No secrets stored for this project.
                </Table.Td>
              </Table.Tr>
            )}
          </Table.Tbody>
        </Table>
      </Card>

      {rotateTarget && (
        <Card withBorder>
          <Title order={5} mb="sm">Rotate {rotateTarget.name}</Title>
          <form onSubmit={rotate}>
            <Group align="flex-end" gap="md" wrap="wrap">
              <PasswordInput
                aria-label="New secret value"
                label="New value"
                placeholder="the replacement value"
                value={rotateTarget.value}
                onChange={(event) =>
                  setRotateTarget({ ...rotateTarget, value: event.currentTarget.value })
                }
                autoComplete="new-password"
                name="secret-rotate-value"
                style={{ minWidth: 320, flex: 1 }}
              />
              <Button
                type="submit"
                loading={busy === rotateTarget.name}
                disabled={!rotateTarget.value}
              >
                Rotate
              </Button>
              <Button
                variant="subtle"
                color="gray"
                disabled={busy === rotateTarget.name}
                onClick={() => setRotateTarget(null)}
              >
                Cancel
              </Button>
            </Group>
          </form>
        </Card>
      )}

      <Card withBorder>
        <Group justify="space-between" align="flex-start">
          <Group gap="sm" align="center">
            <Title order={5}>Export</Title>
            <Text size="xs" c="dimmed">
              Every secret of the project, values included.
            </Text>
          </Group>
          <Button
            size="xs"
            variant="light"
            color="indigo"
            loading={busy === 'export'}
            disabled={busy !== null && busy !== 'export'}
            onClick={exportAll}
          >
            Export secrets
          </Button>
        </Group>
        {exported && (
          <pre style={{ marginTop: 12, fontSize: 12, overflowX: 'auto' }}>
            {JSON.stringify(exported, null, 2)}
          </pre>
        )}
      </Card>
    </Stack>
  )
}

function ColorSchemeToggle() {
  const { colorScheme, toggleColorScheme } = useMantineColorScheme()
  return (
    <UnstyledButton
      onClick={toggleColorScheme}
      title={colorScheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
      aria-label="Toggle dark mode"
    >
      {colorScheme === 'dark' ? (
        <IconSun size={18} stroke={1.5} />
      ) : (
        <IconMoonStars size={18} stroke={1.5} />
      )}
    </UnstyledButton>
  )
}

// Maps a URL path to the section and (optionally) the selected host. The
// project is a query parameter so every scoped screen is bookmarkable.
function sectionFromPath(pathname) {
  const safeDecode = (s) => {
    try {
      return decodeURIComponent(s)
    } catch {
      return s
    }
  }
  const hostMatch = pathname.match(/^\/hosts\/(.+)$/)
  if (hostMatch) {
    return { section: 'Hosts', selectedHost: safeDecode(hostMatch[1]) }
  }
  if (pathname === '/hosts') return { section: 'Hosts', selectedHost: null }
  const runMatch = pathname.match(/^\/runs\/([^/]+)$/)
  if (runMatch) {
    return { section: `Run #${safeDecode(runMatch[1])}`, selectedHost: null }
  }
  if (pathname === '/playbooks') return { section: 'Playbooks', selectedHost: null }
  if (pathname === '/tokens') return { section: 'Tokens', selectedHost: null }
  if (pathname === '/ssh') return { section: 'SSH', selectedHost: null }
  if (pathname === '/secrets') return { section: 'Secrets', selectedHost: null }
  // /api-spec instead of /api: the dev server proxies /api/* to the backend.
  if (pathname === '/api-spec') return { section: 'API', selectedHost: null }
  return { section: 'Dashboard', selectedHost: null }
}

function HostDetailRoute({ hosts, project, playbooks, runHref, loading, onBack }) {
  const { host } = useParams()
  const [params] = useSearchParams()
  const initialPlaybook = params.get('playbook') || ''
  if (loading) {
    return <Center py="xl"><Loader /></Center>
  }
  const record = hosts.find((h) => h.name === host)
  if (!record) {
    return (
      <Alert color="gray" title="Host not found">
        It may have been removed from the inventory.
      </Alert>
    )
  }
  return (
    <HostDetail
      host={host}
      record={record}
      project={project}
      playbooks={playbooks}
      runHref={runHref}
      onBack={onBack}
      initialPlaybook={initialPlaybook}
    />
  )
}

function RunDetailRoute({ project, playbooks, loading, onBack }) {
  const { run } = useParams()
  const [params] = useSearchParams()
  const host = params.get('host') || ''
  const playbook = params.get('playbook') || playbooks.find((pb) => pb.name)?.name || ''
  return (
    <RunDetail
      runID={run}
      project={project}
      playbook={playbook}
      host={host}
      loading={loading}
      onBack={onBack}
    />
  )
}

export default function App() {
  // undefined: checking; null: auth on, not logged in; object: who we are.
  const [me, setMe] = useState(undefined)
  const [loadError, setLoadError] = useState(null)

  const loadMe = useCallback(async () => {
    try {
      setMe(await fetchMe())
    } catch (err) {
      setLoadError(err.message)
    }
  }, [])

  useEffect(() => {
    loadMe()
  }, [loadMe])

  if (loadError) {
    return (
      <Center h="100vh">
        <Alert color="red" title="Could not reach the server">
          {loadError}
        </Alert>
      </Center>
    )
  }
  if (me === undefined) {
    return (
      <Center h="100vh">
        <Loader />
      </Center>
    )
  }
  if (me === null) {
    return <LoginScreen onSuccess={setMe} />
  }
  return (
    <AppInner
      onLogout={async () => {
        await logout()
        setMe(null)
      }}
    />
  )
}

function AppInner({ onLogout }) {
  const [projects, setProjects] = useState(null)
  const [projectData, setProjectData] = useState({})
  const [error, setError] = useState(null)
  const [dataReloadKey, setDataReloadKey] = useState(0)
  const [mobileOpened, { toggle: toggleMobile, close: closeMobile }] =
    useDisclosure(false)
  const [navCollapsed, { toggle: toggleNav }] = useDisclosure(false)

  const location = useLocation()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const { section, selectedHost } = sectionFromPath(location.pathname)
  const selectedProject = params.get('project') || ''
  const current = projectData[selectedProject]
  const scopeLoaded = Boolean(current)
  const match = params.get('match') || ''
  const [debouncedMatch] = useDebouncedValue(match, 250)
  const group = params.get('group') || ''
  // The group filter options are the union of the groups on the project's
  // hosts; the full per-project host list is already loaded for the
  // dashboard counts, so no extra request is needed.
  const groupOptions = useMemo(() => {
    const set = new Set()
    for (const h of current?.hosts || []) {
      for (const g of h.groups || []) set.add(g)
    }
    return [...set].sort()
  }, [current])
  // The search input is the URL's `match` parameter. Keep it scoped to the
  // list page so selectors on other screens still see the whole project.
  const hostsPage = usePagedList(
    'hosts', selectedProject,
    location.pathname === '/hosts' ? debouncedMatch : '',
    dataReloadKey,
    group,
  )
  const playbooksPage = usePagedList(
    'playbooks', selectedProject,
    location.pathname === '/playbooks' ? debouncedMatch : '',
    dataReloadKey,
  )
  const hosts = hostsPage.items
  const playbooks = playbooksPage.items

  // /api/v1/projects is the single discovery read; it returns the flat list of
  // projects. No stats endpoint and no extra per-project listing is needed to
  // discover the scope.
  const refreshProjects = useCallback(async () => {
    try {
      const res = await fetch(`${V1}/projects`)
      if (!res.ok) throw new Error(`HTTP ${res.status}`)
      const raw = asArray(await readJSON(res))
      setProjects(raw.filter((p) => p?.name))
      setError(null)
    } catch (err) {
      setError(err.message)
    }
  }, [])

  useEffect(() => {
    refreshProjects()
  }, [refreshProjects])

  // Fill the URL with a valid project once the list is known, and repair stale
  // deep links (a project that no longer exists).
  useEffect(() => {
    if (!projects || projects.length === 0) return
    const valid = projects.some((p) => p.name === selectedProject)
    const project = valid ? selectedProject : projects[0].name
    if (project === selectedProject) return
    const next = new URLSearchParams(params)
    if (project) next.set('project', project)
    else next.delete('project')
    setParams(next, { replace: true })
  }, [projects, params, selectedProject, setParams])

  // Per-project data: detail, hosts and playbooks. These are also the source
  // of every dashboard count; there is no stats endpoint at all.
  useEffect(() => {
    if (!projects) return undefined
    let active = true
    ;(async () => {
      try {
        const entries = await Promise.all(projects.map(async (project) => {
          const [detailRes, hostsRes, playbooksRes] = await Promise.all([
            fetch(projectPath(project.name)),
            fetch(projectPath(project.name, 'hosts')),
            fetch(projectPath(project.name, 'playbooks')),
          ])
          if (!detailRes.ok || !hostsRes.ok || !playbooksRes.ok) {
            throw new Error(`HTTP ${detailRes.status}/${hostsRes.status}/${playbooksRes.status}`)
          }
          return [project.name, {
            project: project.name,
            detail: asObject(await detailRes.json()),
            hosts: normalizeHosts(await hostsRes.json()),
            playbooks: normalizePlaybooks(await playbooksRes.json()),
          }]
        }))
        if (active) {
          setProjectData(Object.fromEntries(entries))
          setError(null)
        }
      } catch (err) {
        if (active) setError(err.message)
      }
    })()
    return () => { active = false }
  }, [projects, dataReloadKey])

  const setScope = (project) => {
    const next = new URLSearchParams(params)
    if (project) next.set('project', project)
    else next.delete('project')
    next.delete('playbook')
    next.delete('host')
    next.delete('match')
    next.delete('group')
    setParams(next)
  }

  const setPlaybook = (name, replace = false) => {
    const next = new URLSearchParams(params)
    if (name) next.set('playbook', name)
    else next.delete('playbook')
    setParams(next, { replace })
  }

  const setMatch = useCallback((value) => {
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (value) next.set('match', value)
      else next.delete('match')
      return next
    }, { replace: true })
  }, [setParams])

  const setGroup = useCallback((value) => {
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (value) next.set('group', value)
      else next.delete('group')
      return next
    }, { replace: true })
  }, [setParams])

  // Navigation keeps the current scope so switching sections does not lose
  // the selected project.
  const withScope = (path) => `${path}${location.search || ''}`
  const hostHrefForPlaybook = (name) => {
    const next = new URLSearchParams()
    if (selectedProject) next.set('project', selectedProject)
    if (name) next.set('playbook', name)
    const query = next.toString()
    return `/hosts${query ? `?${query}` : ''}`
  }
  const runHref = (run, { playbook: pb = '', host: h = '' } = {}) => {
    const next = new URLSearchParams()
    if (selectedProject) next.set('project', selectedProject)
    if (pb) next.set('playbook', pb)
    if (h) next.set('host', h)
    const query = next.toString()
    return `/runs/${encodeURIComponent(run)}${query ? `?${query}` : ''}`
  }
  const openHost = (name) => {
    closeMobile()
    navigate(withScope(`/hosts/${encodeURIComponent(name)}`))
  }
  const refreshData = useCallback(() => {
    refreshProjects()
    setDataReloadKey((n) => n + 1)
  }, [refreshProjects])

  const goSection = (label) => {
    closeMobile()
    // Name and group filters belong to one list page; do not carry them to
    // another one.
    const next = new URLSearchParams(location.search)
    next.delete('match')
    next.delete('group')
    const query = next.toString()
    const target = (path) => `${path}${query ? `?${query}` : ''}`
    refreshData()
    if (label === 'Hosts') navigate(target('/hosts'))
    else if (label === 'Playbooks') navigate(target('/playbooks'))
    else if (label === 'Tokens') navigate(target('/tokens'))
    else if (label === 'SSH') navigate(target('/ssh'))
    else if (label === 'Secrets') navigate(target('/secrets'))
    else if (label === 'API') navigate(target('/api-spec'))
    else navigate(target('/'))
  }

  if (projects === null && !error) {
    return (
      <Center h="100vh">
        <Loader />
      </Center>
    )
  }

  const headerTitle = section === 'Hosts' && selectedHost
    ? selectedHost
    : section

  return (
    <AppShell
      header={{ height: 56 }}
      navbar={{
        width: navCollapsed ? 72 : 300,
        breakpoint: 'sm',
        collapsed: { mobile: !mobileOpened },
      }}
    >
      <AppShell.Header>
        <Group h="100%" px="md" justify="space-between">
          <Group gap="sm" align="center">
            <Burger
              opened={mobileOpened}
              onClick={toggleMobile}
              hiddenFrom="sm"
              size="sm"
            />
            <ActionIcon
              variant="outline"
              color="gray"
              size="md"
              onClick={toggleNav}
              visibleFrom="sm"
              aria-label="Toggle sidebar"
              title={navCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}
            >
              <IconLayoutSidebar size={20} stroke={1.5} />
            </ActionIcon>
            <Title order={4}>{headerTitle}</Title>
          </Group>
          <Group gap="sm">
            <ColorSchemeToggle />
          </Group>
        </Group>
      </AppShell.Header>

      <AppShell.Navbar p={0}>
        <NavbarSegmented
          active={section}
          onSection={goSection}
          projects={projects || []}
          selectedProject={selectedProject}
          onScopeChange={setScope}
          onLogout={onLogout}
          collapsed={navCollapsed}
        />
      </AppShell.Navbar>

      <AppShell.Main style={{ height: '100vh', overflow: 'auto' }}>
        <Stack gap="lg" p="lg" h="100%" style={{ minHeight: 0 }}>
          {error && (
            <Alert color="red" title="API unavailable">{error}</Alert>
          )}

          <Routes>
            <Route path="/" element={<Dashboard data={Object.values(projectData)} onRefresh={refreshData} />} />
            <Route
              path="/hosts"
              element={
                <HostsTable
                  hosts={hosts}
                  playbooks={playbooks}
                  playbook={params.get('playbook') || ''}
                  onPlaybookChange={setPlaybook}
                  onHost={openHost}
                  group={group}
                  onGroupChange={setGroup}
                  groupOptions={groupOptions}
                  match={match}
                  onMatchChange={setMatch}
                  loadMore={hostsPage.loadMore}
                  hasMore={hostsPage.hasMore}
                  listError={hostsPage.error}
                  loading={hostsPage.loading || !scopeLoaded}
                  loadingMore={hostsPage.loadingMore}
                  onRefresh={refreshData}
                />
              }
            />
            <Route
              path="/hosts/:host"
              element={
                <HostDetailRoute
                  hosts={hosts}
                  project={selectedProject}
                  playbooks={playbooks}
                  runHref={runHref}
                  loading={hostsPage.loading || !scopeLoaded}
                  onBack={() => navigate(withScope('/hosts'))}
                />
              }
            />
            <Route
              path="/playbooks"
              element={
                <PlaybooksView
                  project={selectedProject}
                  playbooks={playbooks}
                  hostHrefForPlaybook={hostHrefForPlaybook}
                  runHref={runHref}
                  onNavigate={closeMobile}
                  match={match}
                  onMatchChange={setMatch}
                  loadMore={playbooksPage.loadMore}
                  hasMore={playbooksPage.hasMore}
                  listError={playbooksPage.error}
                  loading={playbooksPage.loading || !scopeLoaded}
                  loadingMore={playbooksPage.loadingMore}
                  onRefresh={refreshData}
                />
              }
            />
            <Route
              path="/runs/:run"
              element={
                <RunDetailRoute
                  project={selectedProject}
                  playbooks={playbooks}
                  loading={playbooksPage.loading || !scopeLoaded}
                  onBack={() => navigate(params.get('host')
                    ? withScope(`/hosts/${encodeURIComponent(params.get('host'))}`)
                    : withScope('/playbooks'))}
                />
              }
            />
            <Route
              path="/ssh"
              element={
                <SSHView
                  key={selectedProject}
                  project={selectedProject}
                />
              }
            />
            <Route
              path="/secrets"
              element={
                <SecretsView
                  key={selectedProject}
                  project={selectedProject}
                />
              }
            />
            <Route
              path="/tokens"
              element={
                <TokensView project={selectedProject} />
              }
            />

            <Route
              path="/api-spec"
              element={
                <Suspense fallback={<Center py="xl"><Loader /></Center>}>
                  <ApiScreen />
                </Suspense>
              }
            />
            <Route path="*" element={<Navigate to={withScope('/')} replace />} />
          </Routes>
        </Stack>
      </AppShell.Main>
    </AppShell>
  )
}
