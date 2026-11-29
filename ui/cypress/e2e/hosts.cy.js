// Hosts list: only the selected collection's hosts are shown; the org and
// collection selectors drive the scoped hosts endpoint.
describe('Hosts', () => {
  beforeEach(() => {
    cy.login()
    cy.visit('/hosts')
    cy.get('h4').contains('Hosts').should('be.visible')
    cy.contains('td', 'web-01')
  })

  const selectOrg = (name) =>
    cy.get('nav select[aria-label="Organization"]').select(name)
  const selectCollection = (name) =>
    cy.contains('label', 'Collection').parent().find('select').select(name)

  it('lists the hosts of the default collection with their details', () => {
    for (const name of ['web-01', 'web-02']) {
      cy.contains('td', name)
    }
    cy.contains('td', 'db-01').should('not.exist')
    cy.get('table tbody tr').should('have.length', 2)
    cy.location('search').should('contain', 'playbook=web')

    cy.contains('td', 'web-01')
      .closest('tr')
      .then((row) => {
        expect(row.text()).to.contain('10.0.1.10')
        expect(row.find('.mantine-Badge-root').text()).to.contain('webservers')
        expect(row.find('.mantine-Badge-root').text()).to.contain('changed')
      })
  })

  it('filters hosts by selected playbook', () => {
    cy.contains('label', 'Playbook').parent().find('select').should('have.value', 'web')
    cy.get('table tbody tr').should('have.length', 2)

    cy.contains('label', 'Playbook').parent().find('select').select('common')
    cy.contains('td', 'web-01')
    cy.contains('td', 'web-02').should('not.exist')
    cy.get('table tbody tr').should('have.length', 1)
    cy.location('search').should('contain', 'playbook=common')
  })

  it('restores the selected playbook from the querystring', () => {
    cy.visit('/hosts?org=default&collection=alpha&playbook=common')
    cy.contains('label', 'Playbook').parent().find('select').should('have.value', 'common')
    cy.contains('td', 'web-01')
    cy.contains('td', 'web-02').should('not.exist')
    cy.get('table tbody tr').should('have.length', 1)
  })

  it('filters hosts by name', () => {
    const search = 'input[placeholder="Search hosts by name"]'
    cy.get(search).type('web-')
    cy.get('table tbody tr').should('have.length', 2)

    cy.get(search).clear().type('DB-01')
    cy.get('table tbody tr').should('have.length', 1)
    cy.get('table tbody tr').should('contain.text', 'No hosts in this collection')

    cy.get(search).clear()
    cy.get('table tbody tr').should('have.length', 2)
  })

  it('switches collections and filters hosts by playbook', () => {
    selectOrg('lab')
    selectCollection('beta')

    // The first playbook only ran on db-01.
    cy.contains('td', 'db-01')
    cy.contains('td', 'adhoc-01').should('not.exist')
    cy.get('table tbody tr').should('have.length', 1)
    cy.location('search').should('contain', 'playbook=databases')

    // bootstrap also ran on adhoc-01.
    cy.contains('label', 'Playbook').parent().find('select').select('bootstrap')
    cy.contains('td', 'db-01')
    cy.contains('td', 'adhoc-01')
    cy.contains('td', 'web-01').should('not.exist')
    cy.get('table tbody tr').should('have.length', 2)
    cy.location('search').should('contain', 'org=lab')
      .and('contain', 'collection=beta')
      .and('contain', 'playbook=bootstrap')
  })

  it('opens a host from its row', () => {
    cy.contains('td', 'web-02').click()
    cy.location('pathname').should('eq', '/hosts/web-02')
    cy.location('search').should('contain', 'collection=alpha').and('contain', 'playbook=web')
  })
})
