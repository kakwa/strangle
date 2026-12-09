import { IconMoonStars, IconSun } from '@tabler/icons-react'
import { UnstyledButton } from '@mantine/core'
import { useMantineColorScheme } from '@mantine/core'

export function ColorSchemeToggle() {
  const { colorScheme, toggleColorScheme } = useMantineColorScheme()
  return (
    <UnstyledButton
      onClick={toggleColorScheme}
      title={
        colorScheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'
      }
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
