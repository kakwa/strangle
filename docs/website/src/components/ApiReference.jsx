import React from 'react'
import useBaseUrl from '@docusaurus/useBaseUrl'

// The Stoplight Elements bundle brings its own global CSS resets, so it is
// served as a standalone page (`static/api/reference.html`) and embedded in an
// iframe to keep those styles from leaking into the rest of the docs site.
export default function ApiReference() {
  const src = useBaseUrl('/api/reference.html')

  return (
    <iframe
      src={src}
      title="HTTP API reference"
      style={{
        width: '100%',
        height: 'calc(100vh - 160px)',
        minHeight: 600,
        border: 0,
      }}
    />
  )
}
