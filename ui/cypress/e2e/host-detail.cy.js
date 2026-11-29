// Host detail: a playbook selector drives the playbook/host-scoped runs URL,
// runs and Ansible facts are split into tabs, new runs can be triggered on the
// host, and each run links to its task detail screen.
describe('Host detail', () => {
  beforeEach(() => {
    cy.login()
  })

  const selectPlaybook = (name) =>
    cy.contains('label', 'Playbook').parent().find('select').select(name)

  it('renders runs for the selected playbook and the host facts', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/hosts/web-01/runs?limit=10',
    ).as('webRuns')
    cy.visit('/hosts/web-01?org=default&collection=alpha')
    cy.wait('@webRuns')

    cy.get('h4').contains('web-01').should('be.visible')
    cy.contains('p', '← back to hosts')

    cy.contains('[role="tab"]', 'Playbook Runs').should('be.visible')
    cy.contains('[role="tab"]', 'Ansible Facts').should('be.visible')
    cy.get('table').contains('a', '#3')
      .should('have.attr', 'href',
        '/runs/3?org=default&collection=alpha&playbook=web&host=web-01')
    cy.get('table').contains('td', 'changed')

    cy.contains('[role="tab"]', 'Ansible Facts').click()
    cy.get('.code-view').should('contain.text', '"ansible_hostname": "web-01"')
      .and('contain.text', '"address": "10.0.1.10"')
    // Facts are rendered as pretty JSON with real source line numbers.
    cy.get('.react-syntax-highlighter-line-number').should('have.length', 7)
      .first().should('contain.text', '1')
    cy.get('.react-syntax-highlighter-line-number').last().should('contain.text', '7')

    cy.contains('[role="tab"]', 'Playbook Runs').click()
    cy.contains('h4', 'Task changes').should('not.exist')
  })

  // Run IDs are nanosecond uint64s: JSON.parse would round this one to
  // 1795986394852385500 and build a link to a run that does not exist.
  it('keeps large run IDs exact in links', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/hosts/web-01/runs?limit=10',
      {
        statusCode: 200,
        headers: { 'content-type': 'application/json' },
        body: '{"data":[{"run_id":1795986394852385654,"host":"web-01",'
          + '"playbook":"web","started_at":"2026-11-29T23:27:56Z",'
          + '"status":"ok","ok":1}],"_links":{}}',
      },
    ).as('bigIDRuns')
    cy.visit('/hosts/web-01?org=default&collection=alpha&playbook=web')
    cy.wait('@bigIDRuns')

    cy.get('table').contains('a', '#1795986394852385654')
      .should('have.attr', 'href',
        '/runs/1795986394852385654?org=default&collection=alpha&playbook=web&host=web-01')
    cy.get('table').contains('a', '#1795986394852385500').should('not.exist')
  })

  it('triggers a run restricted to this host', () => {
    cy.intercept(
      'POST',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/hosts/web-01/runs',
    ).as('triggerHostRun')
    cy.visit('/hosts/web-01?org=default&collection=alpha')

    cy.get('input[aria-label="Run comment"]').type('one host')
    cy.contains('button', 'Run on this host').click()
    cy.wait('@triggerHostRun').then(({ request, response }) => {
      expect(request.body).to.deep.equal({ comment: 'one host' })
      expect(response.statusCode).to.eq(202)
      expect(response.body.limit).to.eq('web-01')
      cy.contains('Run queued').closest('.mantine-Alert-root')
        .should('contain.text', `Run #${response.body.run_id} queued on web-01`)
      cy.contains('a', `#${response.body.run_id}`).should('have.attr', 'href',
        `/runs/${response.body.run_id}?org=default&collection=alpha&playbook=web&host=web-01`)
    })
  })

  it('refetches runs when another playbook is selected', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/*/hosts/web-01/runs?limit=10',
    ).as('hostRuns')
    cy.visit('/hosts/web-01?org=default&collection=alpha')
    cy.wait('@hostRuns')
    cy.get('table').contains('td', '#3')

    selectPlaybook('common')
    cy.wait('@hostRuns')
    cy.get('table').contains('td', '#1')
    cy.get('table').contains('td', '#3').should('not.exist')
  })

  it('auto-selects the first playbook with runs for the host', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/lab/collections/beta/playbooks/bootstrap/hosts/adhoc-01/runs?limit=10',
    ).as('bootstrapRuns')
    cy.visit('/hosts/adhoc-01?org=lab&collection=beta')
    cy.wait('@bootstrapRuns')

    cy.contains('label', 'Playbook').parent().find('select').should('have.value', 'bootstrap')
    cy.get('table').contains('td', '#5')
    cy.get('table').contains('td', 'changed')
  })

  it('shows an empty state for a host without runs in the playbook', () => {
    cy.visit('/hosts/web-02?org=default&collection=alpha')
    cy.contains('No runs recorded for this host in web yet')
  })

  it('navigates back to the hosts list with the scope preserved', () => {
    cy.visit('/hosts/web-01?org=default&collection=alpha')
    cy.contains('p', '← back to hosts').click()
    cy.location('pathname').should('eq', '/hosts')
    cy.location('search').should('contain', 'collection=alpha')
  })
})
