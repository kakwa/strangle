// @ts-check

/** @type {import('@docusaurus/plugin-content-docs').SidebarsConfig} */
const sidebars = {
  docsSidebar: [
    'index',
    {
      type: 'category',
      label: 'Strangle Setup',
      collapsed: false,
      items: [
        'demo-setup',
        'howto-server-setup',
        'howto-oidc-auth',
        'howto-ldap-auth',
        'howto-ssh',
        'howto-secrets',
        'howto-vault-secrets',
      ],
    },
    {
      type: 'category',
      label: 'Reference',
      collapsed: false,
      items: [
        'reference-server-yml',
        'reference-project-yml',
        'reference-strangle-yml',
        'reference-ssh',
        'reference-secrets',
        'reference-facts',
        'reference-api',
        'problems',
      ],
    },
    {
      type: 'category',
      label: 'Internals',
      collapsed: true,
      items: [
        'internals/int-architecture',
        'internals/int-code-layout',
        'internals/int-database-schema',
        'internals/int-api-pagination',
        'internals/int-secret-rotation',
      ],
    },
  ],
};

module.exports = sidebars;