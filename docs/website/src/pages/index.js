import React from 'react';
import Link from '@docusaurus/Link';
import Layout from '@theme/Layout';
import useBaseUrl from '@docusaurus/useBaseUrl';

export default function Home() {
  return (
    <Layout
      title="Strangle"
      description="An Ansible control server that keeps your infrastructure in sync with your playbooks.">
      <header className="hero hero--primary heroBanner">
        <div className="container">
          <img className="heroLogo" src={useBaseUrl('/img/strangle_logo.svg')} alt="Strangle logo" />
          <h1 className="hero__title">Strangle</h1>
          <p className="heroSubtitle">
            An Ansible control server that keeps your infrastructure in sync with your playbooks.
          </p>
          <div>
            <Link className="button button--secondary button--lg" to="/docs/">
              Read the documentation
            </Link>
          </div>
        </div>
      </header>
      <main className="container" style={{padding: '2rem 0 3rem'}}>
        <div className="row">
          <div className="col col--4">
            <h3>Scheduled playbooks</h3>
            <p>Run Ansible playbooks on a schedule in a sandboxed environment and report errors and resource changes.</p>
          </div>
          <div className="col col--4">
            <h3>Facts and secrets</h3>
            <p>Record Ansible facts, manage secrets with masking and rotation, and integrate with Vault/OpenBao.</p>
          </div>
          <div className="col col--4">
            <h3>Git and webhooks</h3>
            <p>Sync projects from Git, trigger runs on demand, and manage everything through the API and web UI.</p>
          </div>
        </div>
      </main>
    </Layout>
  );
}
