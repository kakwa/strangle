import { useMemo } from 'react'
import {
  IconApi,
  IconBook,
  IconFingerprint,
  IconGauge,
  IconKey,
  IconLogout,
  IconServer2,
} from '@tabler/icons-react'
import { NativeSelect, Stack, UnstyledButton } from '@mantine/core'
import classes from './NavbarSegmented.module.css'

const sections = [
  { icon: IconGauge, label: 'Dashboard' },
  { icon: IconBook, label: 'Playbooks' },
  { icon: IconServer2, label: 'Hosts' },
  { icon: IconFingerprint, label: 'SSH' },
  { icon: IconKey, label: 'Tokens' },
  { icon: IconApi, label: 'API' },
]

export function NavbarSegmented({
  active,
  onSection,
  orgs,
  selectedOrg,
  selectedCollection,
  onScopeChange,
  onLogout,
  collapsed = false,
}) {
  const activeSection = active.toLowerCase()
  const orgData = useMemo(
    () => (orgs || []).map((o) => ({ label: o.name, value: o.name })),
    [orgs],
  )
  const activeOrg = selectedOrg || orgData[0]?.value || ''
  const collections = (orgs || []).find((o) => o.name === activeOrg)?.collections || []

  return (
    <nav className={classes.navbar} data-collapsed={collapsed || undefined}>
      <div>
        {orgData.length > 0 && !collapsed && (
          <Stack gap="xs">
            <NativeSelect
              aria-label="Organization"
              label="Organization"
              size="xs"
              value={activeOrg}
              onChange={(event) => {
                const org = event.currentTarget.value
                const firstCollection = (orgs || []).find((o) => o.name === org)
                  ?.collections?.[0]?.name || ''
                onScopeChange(org, firstCollection)
              }}
              data={orgData}
            />
            <NativeSelect
              aria-label="Collection"
              label="Collection"
              size="xs"
              value={selectedCollection || collections[0]?.name || ''}
              onChange={(event) => onScopeChange(activeOrg, event.currentTarget.value)}
              data={collections.map((c) => c.name)}
              disabled={collections.length === 0}
            />
          </Stack>
        )}
      </div>

      <div className={classes.navbarMain} style={{ marginTop: 'var(--mantine-spacing-md)' }}>
        {sections.map((item) => (
          <UnstyledButton
            key={item.label}
            className={classes.link}
            data-active={item.label.toLowerCase() === activeSection || undefined}
            aria-label={item.label}
            title={collapsed ? item.label : undefined}
            onClick={(event) => {
              event.preventDefault()
              onSection(item.label)
            }}
          >
            <item.icon className={classes.linkIcon} stroke={1.5} />
            {!collapsed && <span>{item.label}</span>}
          </UnstyledButton>
        ))}
      </div>

      <div className={classes.footer}>
        <a
          href="#"
          className={classes.link}
          onClick={(event) => {
            event.preventDefault()
            onLogout()
          }}
        >
          <IconLogout className={classes.linkIcon} stroke={1.5} />
          {!collapsed && <span>Logout</span>}
        </a>
      </div>
    </nav>
  )
}
