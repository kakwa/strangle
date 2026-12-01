// SSH view: two tabs, both collection-scoped. "SSH keys" stores and deletes
// the private keys used to dial the collection's hosts; "Host keys" lists the
// host keys awaiting a trust decision and decides them with a PATCH JSON-Patch
// document on /hosts/:host. A decided key leaves the list.
describe('SSH view', () => {
  beforeEach(() => {
    cy.login()
    cy.request('POST', '/api/v1/_mock/reset-hostkeys')
    cy.visit('/ssh?org=default&collection=alpha')
    cy.contains('h4', 'SSH').should('be.visible')
  })

  const selectOrg = (name) =>
    cy.get('nav select[aria-label="Organization"]').select(name)
  const selectCollection = (name) =>
    cy.contains('label', 'Collection').parent().find('select').select(name)

  it('lists the stored private keys of the collection', () => {
    cy.contains('[role="tab"]', 'SSH keys').should('be.visible')
    cy.contains('td', 'deploy')
    cy.contains('td', 'SHA256:').should('exist')
    cy.contains('td', '10.0.1.10').should('not.exist')
  })

  it('stores a new private key', () => {
    cy.intercept('POST', '/api/v1/orgs/default/collections/alpha/ssh-keys').as('storeKey')
    cy.get('input[aria-label="Key name"]').type('web')
    cy.get('textarea[aria-label="Private key material"]').type('mock-web-material')
    cy.contains('button', 'Store key').click()
    cy.wait('@storeKey').then(({ request, response }) => {
      expect(request.body.name).to.eq('web')
      expect(request.body.private_key).to.eq('mock-web-material')
      expect(request.body).to.not.have.property('passphrase')
      expect(response.statusCode).to.eq(201)
      expect(response.body.fingerprint).to.match(/^SHA256:/)
    })
    cy.contains('td', 'web')
    cy.contains('td', 'deploy').should('still.exist')
  })

  it('stores a key with a passphrase', () => {
    cy.intercept('POST', '/api/v1/orgs/default/collections/alpha/ssh-keys').as('storeKey')
    cy.get('input[aria-label="Key name"]').type('bastion')
    cy.get('input[aria-label="Key passphrase"]').type('s3cret')
    cy.get('textarea[aria-label="Private key material"]').type('mock-bastion-material')
    cy.contains('button', 'Store key').click()
    cy.wait('@storeKey').then(({ request }) => {
      expect(request.body.passphrase).to.eq('s3cret')
    })
    cy.contains('td', 'bastion')
  })

  it('deletes a stored private key', () => {
    cy.intercept('DELETE', '/api/v1/orgs/default/collections/alpha/ssh-keys/deploy').as('deleteKey')
    cy.contains('tr', 'deploy').contains('button', 'Delete').click()
    cy.wait('@deleteKey').then(({ response }) => {
      expect(response.statusCode).to.eq(204)
    })
    cy.contains('td', 'deploy').should('not.exist')
    cy.contains('No SSH private keys stored')
  })

  it('approves a host key with a PATCH JSON-Patch document', () => {
    cy.intercept(
      'PATCH',
      '/api/v1/orgs/default/collections/alpha/hosts/10.0.1.10',
    ).as('approveKey')
    cy.contains('[role="tab"]', 'Host keys').click()
    cy.contains('td', '10.0.1.10')
    cy.contains('td', 'SHA256:mock-alpha-key')
    cy.contains('td', 'pending')

    cy.contains('tr', '10.0.1.10').contains('button', 'Approve').click()
    cy.wait('@approveKey').then(({ request, response }) => {
      expect(request.body).to.deep.equal([
        { op: 'replace', path: '/status', value: 'approved' },
        { op: 'replace', path: '/fingerprint', value: 'SHA256:mock-alpha-key' },
      ])
      expect(response.statusCode).to.eq(200)
      expect(response.body).to.deep.equal({ status: 'approved', host: '10.0.1.10' })
    })

    // The decision leaves the list: the tab reloads and the row is gone.
    cy.contains('tr', '10.0.1.10').should('not.exist')
    cy.contains('No host keys awaiting a decision')
    cy.request('/api/v1/orgs/default/collections/alpha/hostkeys').then(({ body }) => {
      expect(body.data).to.have.length(0)
    })
  })

  it('rejects a key of another collection through its own scope', () => {
    cy.intercept(
      'PATCH',
      '/api/v1/orgs/lab/collections/beta/hosts/10.0.2.20',
    ).as('rejectKey')
    selectOrg('lab')
    selectCollection('beta')
    cy.contains('[role="tab"]', 'Host keys').click()
    cy.contains('td', '10.0.2.20')

    cy.contains('tr', '10.0.2.20').contains('button', 'Reject').click()
    cy.wait('@rejectKey').then(({ request, response }) => {
      expect(request.body).to.deep.equal([
        { op: 'replace', path: '/status', value: 'rejected' },
      ])
      expect(response.statusCode).to.eq(200)
      expect(response.body).to.deep.equal({ status: 'rejected', host: '10.0.2.20' })
    })
    cy.contains('tr', '10.0.2.20').should('not.exist')
    cy.contains('No host keys awaiting a decision')
  })
})
