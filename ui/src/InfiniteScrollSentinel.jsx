import { useEffect, useRef } from 'react'

// A sentinel below the table loads the next page once it scrolls into view.
// A scroll listener on the capture phase also sees scrolling inside
// AppShell.Main, which is the element that actually scrolls on these pages.
// `watch` changes with the item count so a still-visible sentinel keeps loading
// until it leaves the viewport or the list is exhausted.
export function InfiniteScrollSentinel({
  enabled,
  hasMore,
  loading,
  watch,
  onLoadMore,
}) {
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
