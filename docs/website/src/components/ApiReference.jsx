import React from 'react';
import useBaseUrl from '@docusaurus/useBaseUrl';

// The Stoplight Elements bundle brings its own global CSS resets, so it is
// served as a standalone page (`static/api/reference.html`) and embedded in
// an iframe to keep those styles from leaking into the rest of the docs site.
// Sizing is owned by the embedding page (see `.apiReferenceFrame` in
// custom.css); this component only owns the iframe itself.
export default function ApiReference({ className }) {
  return (
    <iframe
      className={className}
      src={useBaseUrl('/api/reference.html')}
      title="HTTP API reference"
    />
  );
}