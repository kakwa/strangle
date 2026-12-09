// @ts-check

/** @type {import('@docusaurus/plugin-content-docs').SidebarsConfig} */
const sidebars = {
  docsSidebar: [
    'index',
    {
      type: 'category',
      label: 'User guides',
      collapsed: false,
      items: [
        'server-configuration',
        'projects',
        'ssh',
        'secrets',
        'secrets-vault',
        'facts',
        'encryption-at-rest',
        'problems',
      ],
    },
    {
      type: 'category',
      label: 'Development',
      collapsed: false,
      items: [
        'development/dev-architecture',
        'development/dev-code-layout',
        'development/dev-database-schema',
        'development/dev-api-pagination',
        'development/dev-secret-rotation',
      ],
    },
  ],
};

module.exports = sidebars;
