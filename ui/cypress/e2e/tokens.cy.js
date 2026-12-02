// API token self-service is project-scoped: list/create/revoke all use
// /api/v1/projects/{project}/tokens. The raw value of a new
// token is shown exactly once in a copyable alert.
describe('Tokens', () => {
  beforeEach(() => {
    cy.login()
    cy.request('POST', '/api/v1/_mock/reset-tokens')
    cy.intercept('GET', '/api/v1/projects/alpha/tokens').as('alphaTokens')
    cy.visit('/tokens?project=alpha')
    cy.wait('@alphaTokens')
    cy.contains('Your API tokens').should('be.visible')
  })

  const selectCollection = (name) =>
    cy.contains('label', 'Collection').parent().find('select').select(name)

  it('shows the empty state with no tokens', () => {
    cy.contains('No tokens yet — create one above.')
  })

  it('creates a token in the selected project, shows the raw value once, and revokes', () => {
    cy.intercept('POST', '/api/v1/projects/alpha/tokens').as('createToken')
    cy.get('input[placeholder="e.g. ci, laptop"]').type('ci')
    cy.contains('button', 'Create token').click()
    cy.wait('@createToken').its('request.body').should('deep.equal', { name: 'ci', ttl_hours: 0 })

    cy.contains('Token ci created')
    cy.get('code').last().should(($code) => {
      expect($code.text()).to.match(/^st_[0-9a-f]{64}$/)
    })

    cy.contains('td', 'ci')
      .closest('tr')
      .should('contain.text', 'st_')
      .and('contain.text', 'never used')

    cy.intercept('DELETE', '/api/v1/projects/alpha/tokens/ci').as('deleteToken')
    cy.contains('td', 'ci').closest('tr').contains('button', 'Revoke').click()
    cy.wait('@deleteToken')
    cy.contains('No tokens yet — create one above.')
  })

  it('rejects a duplicate token name in the same project', () => {
    cy.get('input[placeholder="e.g. ci, laptop"]').type('dup')
    cy.contains('button', 'Create token').click()
    cy.contains('Token dup created')

    cy.get('input[placeholder="e.g. ci, laptop"]').type('dup')
    cy.contains('button', 'Create token').click()
    cy.contains('Token request failed')
    cy.contains('token "dup" already exists')
  })

  it('isolates tokens by project', () => {
    cy.get('input[placeholder="e.g. ci, laptop"]').type('scoped')
    cy.contains('button', 'Create token').click()
    cy.contains('Token scoped created')

    selectCollection('beta')
    cy.contains('No tokens yet — create one above.')

    selectCollection('alpha')
    cy.contains('td', 'scoped')
  })
})
