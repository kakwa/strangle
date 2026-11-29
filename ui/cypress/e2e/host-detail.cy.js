// Host detail: a playbook selector drives the playbook/host-scoped runs URL,
// runs and Ansible facts are split into tabs, and the removed task-changes
// panel is absent.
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
    cy.get('table').contains('td', '#3')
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
