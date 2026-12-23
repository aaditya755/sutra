import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import linksValidator from 'starlight-links-validator';
import llmsTxt from 'starlight-llms-txt';
import sidebar from './sidebar.mjs';

const site = 'https://debrajrout.github.io';
const image = `${site}/sutra/workflow-preview.png`;
const meta = (attrs) => ({ tag: 'meta', attrs });

export default defineConfig({
  site,
  base: '/sutra',
  trailingSlash: 'always',
  outDir: '../site',
  integrations: [
    starlight({
      title: 'Sutra',
      description: 'Sutra is an open-source, self-hosted durable workflow engine for Go, backed by PostgreSQL.',
      logo: { src: './public/sutra-mark.svg', alt: '' },
      favicon: '/sutra-mark.svg',
      social: [{ icon: 'github', label: 'Sutra on GitHub', href: 'https://github.com/debrajrout/sutra' }],
      customCss: ['./src/styles/fonts.css', './src/styles/theme.css'],
      components: {
        SiteTitle: './src/components/SiteTitle.astro',
        Head: './src/components/Head.astro',
        Hero: './src/components/Hero.astro',
        Footer: './src/components/Footer.astro',
      },
      head: [
        meta({ property: 'og:image', content: image }),
        meta({ property: 'og:image:width', content: '1280' }),
        meta({ property: 'og:image:height', content: '640' }),
        meta({ property: 'og:image:alt', content: 'Sutra, durable workflows for Go, backed by PostgreSQL' }),
        meta({ name: 'twitter:image', content: image }),
      ],
      sidebar,
      expressiveCode: {
        themes: ['github-dark-default', 'github-light-default'],
        styleOverrides: { borderRadius: '0.6rem', codeFontFamily: 'var(--sl-font-mono)', codeFontSize: '0.82rem', codeBackground: 'var(--code-bg)', borderColor: 'var(--line)',
          frames: { frameBoxShadowCssValue: 'none', editorBackground: 'var(--code-bg)', terminalBackground: 'var(--code-bg)' } },
      },
      plugins: [
        linksValidator({ errorOnLocalLinks: false, exclude: ['/sutra/', '/sutra/*.png', '/sutra/*.svg'] }),
        llmsTxt({ projectName: 'Sutra', description: 'Self-hosted durable workflow engine for Go, backed by PostgreSQL.' }),
      ],
    }),
  ],
});
