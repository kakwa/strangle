import { useState } from 'react'
import { IconAlertTriangle, IconBell, IconShieldKey } from '@tabler/icons-react'
import {
  ActionIcon,
  Group,
  Indicator,
  Popover,
  ScrollArea,
  Text,
  ThemeIcon,
  UnstyledButton,
} from '@mantine/core'
import { useNavigate } from 'react-router-dom'
import classes from './NotificationTray.module.css'

// Icon and accent color per notification kind; unknown kinds fall back to a
// plain bell.
const KINDS = {
  hostkeys: { icon: IconShieldKey, color: 'orange' },
  failingHosts: { icon: IconAlertTriangle, color: 'red' },
}

// NotificationTray is the bell in the header. App builds the entries — one
// per project with SSH host keys awaiting a decision, and one per project
// with failing hosts — and each entry links to the screen that handles it.
export function NotificationTray({ notifications }) {
  const [opened, setOpened] = useState(false)
  const navigate = useNavigate()
  const count = notifications.length

  const open = (notification) => {
    setOpened(false)
    navigate(notification.href)
  }

  return (
    <div data-testid="notification-tray">
      <Popover
        opened={opened}
        onChange={setOpened}
        position="bottom-end"
        width={380}
        shadow="md"
      >
        <Popover.Target>
          <Indicator
            label={count}
            disabled={count === 0}
            size={16}
            color="red"
            offset={4}
          >
            <ActionIcon
              variant="subtle"
              color="gray"
              size="md"
              onClick={() => setOpened((prev) => !prev)}
              aria-label="Notifications"
              title="Notifications"
            >
              <IconBell size={20} stroke={1.5} />
            </ActionIcon>
          </Indicator>
        </Popover.Target>
        <Popover.Dropdown p="xs">
          <Text size="sm" fw={700} px="xs" pb="xs">
            Notifications
          </Text>
          {count === 0 ? (
            <Text size="sm" c="dimmed" px="xs" pb="sm">
              No notifications.
            </Text>
          ) : (
            <ScrollArea.Autosize mah={320}>
              {notifications.map((notification) => {
                const kind = KINDS[notification.kind] || {}
                const Icon = kind.icon || IconBell
                return (
                  <UnstyledButton
                    key={notification.id}
                    className={classes.item}
                    onClick={() => open(notification)}
                  >
                    <Group gap="sm" wrap="nowrap" align="flex-start">
                      <ThemeIcon color={kind.color} variant="light" size={32}>
                        <Icon size={18} stroke={1.5} />
                      </ThemeIcon>
                      <div>
                        <Text size="sm" fw={500}>
                          {notification.title}
                        </Text>
                        <Text size="xs" c="dimmed">
                          {notification.text}
                        </Text>
                      </div>
                    </Group>
                  </UnstyledButton>
                )
              })}
            </ScrollArea.Autosize>
          )}
        </Popover.Dropdown>
      </Popover>
    </div>
  )
}
