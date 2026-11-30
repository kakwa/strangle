// Run detail: the last-run links open a scoped screen with aggregate metadata
// and the per-task results of that run, filterable by status and expandable in
// place. Assertions are scoped to <main> because the sidebar repeats the run
// number as the section title.
describe('Run detail', () => {
  beforeEach(() => {
    cy.login()
  })

  it('shows playbook run metadata, tasks and a task diff', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/runs/42',
    ).as('runDetail')
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/runs/42/tasks?limit=50',
    ).as('runTasks')
    cy.visit('/runs/42?org=default&collection=alpha&playbook=web')
    cy.wait('@runDetail')
    cy.wait('@runTasks')

    cy.get('main').contains('h4', 'Run #42').should('be.visible')
    cy.get('main').contains('h4', 'Run #42').closest('.mantine-Card-root')
      .should('contain.text', 'ok').and('contain.text', 'web')
      .and('contain.text', 'Started:').and('contain.text', 'Duration:')
    // One changed + two ok tasks in the fixture: quick filters narrow the
    // visible rows and "All" restores them.
    cy.get('main').contains('button', 'changed (1)').should('be.visible')
    cy.get('main').contains('button', 'ok (2)').should('be.visible')
    cy.get('main').contains('button', 'changed (1)').click()
    cy.get('main').contains('1 of 3 shown').should('be.visible')
    cy.get('main table').should('contain.text', 'web-01').and('not.contain.text', 'web-02')
    cy.get('main').contains('button', 'All (3)').click()
    cy.get('main table').should('contain.text', 'web-02')

    cy.get('main table').contains('td', 'Install nginx').should('be.visible')
    cy.get('main table').contains('td', 'web-01').should('be.visible')
    cy.get('main table').contains('tr', 'Install nginx')
      .contains('button', 'Show').click()
    cy.get('main table').should('contain.text', 'Diff').and('contain.text', '+present')
    cy.get('main table').contains('button', 'Hide').should('be.visible')
    cy.contains('p', '← back to playbooks')
  })

  it('shows only the requested host on a host-scoped run', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/default/collections/alpha/playbooks/web/hosts/web-01/runs/3/tasks?limit=50',
    ).as('hostWeb01Tasks')
    cy.visit('/runs/3?org=default&collection=alpha&playbook=web&host=web-01')
    cy.wait('@hostWeb01Tasks')

    cy.get('main table').should('contain.text', 'web-01').and('not.contain.text', 'web-02')
  })

  it('shows a failed host-scoped run with its task error', () => {
    cy.intercept(
      'GET',
      '/api/v1/orgs/lab/collections/beta/playbooks/databases/hosts/db-01/runs/4/tasks?limit=50',
    ).as('hostRunTasks')
    cy.visit('/runs/4?org=lab&collection=beta&playbook=databases&host=db-01')
    cy.wait('@hostRunTasks')

    cy.get('main').contains('h4', 'Run #4').closest('.mantine-Card-root')
      .should('contain.text', 'failed').and('contain.text', 'db-01')
    cy.get('main table').contains('td', 'Start PostgreSQL').should('be.visible')
    cy.get('main table').contains('tr', 'Start PostgreSQL')
      .contains('button', 'Show').click()
    cy.get('main table').should('contain.text', 'Error').and('contain.text', 'database unreachable')
    cy.contains('p', '← back to host')
  })

  it('reports an unknown run', () => {
    cy.visit('/runs/999999?org=default&collection=alpha&playbook=web')
    cy.get('main').contains('Could not load run').should('be.visible')
    cy.get('main').contains('Run not found').should('be.visible')
  })
})
