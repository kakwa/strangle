// Dark mode: the header toggle flips the theme and the choice persists
// across reloads (stored under the same key the inline index.html script
// reads: mantine-color-scheme-value).
describe('Dark mode', () => {
  before(() => {
    cy.clearLocalStorage()
  })

  beforeEach(() => {
    cy.login()
  })

  it('toggles the theme and persists it across a reload', () => {
    cy.visit('/')

    // Fresh profile, system preference is light in headless Chrome.
    cy.get('html').should('have.attr', 'data-mantine-color-scheme', 'light')

    cy.get('[aria-label="Toggle dark mode"]').click()
    cy.get('html').should('have.attr', 'data-mantine-color-scheme', 'dark')

    // After a reload the inline script applies the persisted scheme before
    // React mounts.
    cy.reload()
    cy.get('html').should('have.attr', 'data-mantine-color-scheme', 'dark')

    // Switch back so later tests start in light mode.
    cy.get('[aria-label="Toggle dark mode"]').click()
    cy.get('html').should('have.attr', 'data-mantine-color-scheme', 'light')
  })

  it('switches the code view theme with the color scheme', () => {
    cy.visit('/playbooks?project=alpha')
    cy.contains('button', 'playbooks/web.yml').click()
    // Monokai light surface (#f7f7f5).
    cy.get('.code-view').should(
      'have.css',
      'background-color',
      'rgb(247, 247, 245)',
    )

    cy.get('[aria-label="Toggle dark mode"]').click()
    // Monokai dark surface (#272822).
    cy.get('.code-view').should(
      'have.css',
      'background-color',
      'rgb(39, 40, 34)',
    )

    cy.get('[aria-label="Toggle dark mode"]').click()
    cy.get('.code-view').should(
      'have.css',
      'background-color',
      'rgb(247, 247, 245)',
    )
  })
})
