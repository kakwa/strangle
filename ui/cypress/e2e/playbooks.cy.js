// Playbooks view: metadata comes from the selected collection's playbooks
// endpoint. Playbook names link to the hosts list, and clicking a configured
// path loads that file into a code block.
describe('Playbooks', () => {
  beforeEach(() => {
    cy.login()
    cy.visit('/playbooks?org=default&collection=alpha')
    cy.contains('h4', 'Playbooks').should('be.visible')
  })

  const selectOrg = (name) =>
    cy.get('nav select[aria-label="Organization"]').select(name)
  const selectCollection = (name) =>
    cy.contains('label', 'Collection').parent().find('select').select(name)

  it('lists playbooks with path, inventory and status', () => {
    cy.contains('td', 'web')
      .closest('tr')
      .should('contain.text', 'playbooks/web.yml')
      .and('contain.text', 'inventory/hosts')

    cy.contains('td', 'common')
      .closest('tr')
      .should('contain.text', 'playbooks/common.yml')
      .and('contain.text', 'inventory/hosts')
  })

  it('shows successful and failed statuses from the collection', () => {
    cy.contains('td', 'web').closest('tr').should('contain.text', 'ok')
    cy.contains('td', 'common').closest('tr').should('contain.text', 'ok')
    cy.contains('button', 'Run').should('not.exist')
    cy.contains('button', 'Check').should('not.exist')
  })

  it('links playbook names to the filtered hosts page', () => {
    cy.contains('a', 'web')
      .should('have.attr', 'href', '/hosts?org=default&collection=alpha&playbook=web')
      .click()

    cy.location('pathname').should('eq', '/hosts')
    cy.location('search').should('contain', 'playbook=web')
    cy.contains('td', 'web-01')
  })

  it('shows the clicked playbook file in a code block', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/files/playbook',
    ).as('playbookFile')

    cy.contains('button', 'playbooks/web.yml').click()
    cy.wait('@playbookFile')

    cy.contains('h5', 'playbooks/web.yml').should('be.visible')
    cy.get('.code-view').should('contain.text', 'name: Install nginx')
    // A trailing newline must not produce an extra, empty numbered line.
    cy.get('.react-syntax-highlighter-line-number').should('have.length', 8)
      .first().should('contain.text', '1')
    cy.get('.react-syntax-highlighter-line-number').last().should('contain.text', '8')
    cy.contains('h4', 'Recent playbook runs').should('not.exist')
  })

  it('shows the clicked inventory file in a code block', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/files/inventory',
    ).as('inventoryFile')

    cy.contains('button', 'inventory/hosts').click()
    cy.wait('@inventoryFile')

    cy.contains('h5', 'inventory/hosts').should('be.visible')
    cy.get('.code-view').should('contain.text', '[webservers]')
      .and('contain.text', 'web-02 ansible_host=10.0.1.11')
    cy.get('.react-syntax-highlighter-line-number').should('have.length.at.least', 3)
  })

  it('switches to another collection and shows its playbooks', () => {
    selectOrg('lab')
    selectCollection('beta')

    cy.contains('td', 'databases').closest('tr').should('contain.text', 'failed')
    cy.contains('td', 'bootstrap').closest('tr').should('contain.text', 'never run')
    cy.contains('td', 'web').should('not.exist')
  })
})
