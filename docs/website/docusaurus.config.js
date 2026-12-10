// @ts-check
const { themes } = require('prism-react-renderer');

/** @type {import('@docusaurus/types').Config} */
const config = {
  title: 'Strangle',
  tagline: 'Strangle: an Ansible Control Server.',
  favicon: 'img/favicon.svg',
  url: 'https://kakwa.github.io',
  baseUrl: '/strangle/',
  organizationName: 'kakwa',
  projectName: 'strangle',
  trailingSlash: false,

  onBrokenLinks: 'warn',
  markdown: {
    mermaid: true,
    hooks: {
      onBrokenMarkdownLinks: 'warn',
    },
  },
  themes: ['@docusaurus/theme-mermaid'],

  i18n: {
    defaultLocale: 'en',
    locales: ['en'],
  },

  presets: [
    [
      'classic',
      /** @type {import('@docusaurus/preset-classic').Options} */ ({
        docs: {
          path: '..',
          exclude: ['website/**'],
          routeBasePath: 'docs',
          sidebarPath: require.resolve('./sidebars.js'),
          editUrl: 'https://github.com/kakwa/strangle/edit/main/docs/',
          showLastUpdateTime: false,
          // "next" is published from main; tagged releases become versioned docs.
          includeCurrentVersion: true,
        },
        blog: false,
        theme: {
          customCss: require.resolve('./src/css/custom.css'),
        },
      }),
    ],
  ],

  // Build-time, fully static full-text search (no server / third-party index).
  plugins: [
    './plugins/mermaid-standalone',
    [
      'docusaurus-plugin-pagefind',
      {
        forceLanguage: 'en',
      },
    ],
  ],

  themeConfig:
    /** @type {import('@docusaurus/preset-classic').ThemeConfig} */ ({
      image: 'img/strangle_logo.svg',
      navbar: {
        title: 'Strangle',
        logo: {
          alt: 'Strangle logo',
          src: 'img/strangle_logo.svg',
        },
        items: [
          {
            type: 'docSidebar',
            sidebarId: 'docsSidebar',
            position: 'left',
            label: 'Documentation',
          },
          {
            type: 'docsVersionDropdown',
            position: 'right',
          },
          {
            href: 'https://github.com/kakwa/strangle',
            label: 'GitHub',
            position: 'right',
          },
        ],
      },
      // Flat (column-less) link list: the theme renders it as a single
      // centered row instead of the default multi-column footer.
      footer: {
        style: 'dark',
        links: [
          { label: 'User guides', to: '/docs/' },
          { label: 'Development', to: '/docs/development/architecture' },
          { label: 'GitHub', href: 'https://github.com/kakwa/strangle' },
        ],
        // The theme injects this string as raw HTML, so angle brackets must
        // be written as entities: a literal "<" breaks the HTML parser and
        // fails the production build.
        copyright: `Copyright © ${new Date().getFullYear()} kakwalab &lt; carpentier.pf AT gmail.com &gt; GPL-3.0-or-later.`,
      },
      mermaid: {
        // Render diagrams at their intrinsic size instead of squeezing them
        // into the content column; wide diagrams (e.g. the database schema)
        // then scroll horizontally and can be opened at full scale.
        // Note: mermaid's ER renderer reads useMaxWidth from its own `er`
        // section, so it has to be set there as well.
        //options: {
        //  useMaxWidth: false,
        //  er: {
        //    useMaxWidth: false,
        //  },
        //},
      },
      prism: {
        theme: themes.github,
        darkTheme: themes.dracula,
        additionalLanguages: ['bash', 'yaml', 'json', 'go', 'ini', 'hcl'],
      },
    }),
};

module.exports = config;
