import React from 'react';
import Link from '@docusaurus/Link';

// Link to the full-screen interactive API reference (src/pages/api-reference.js)
// from markdown, where a plain root-relative href would not get the site
// baseUrl prepended.
export default function ApiReferenceLink() {
  return (
    <Link className="button button--secondary" to="/api-reference">
      Open the interactive API reference
    </Link>
  );
}