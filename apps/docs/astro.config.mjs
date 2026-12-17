// @ts-check
import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';

const repo = 'https://github.com/tbdsux/encore';

export default defineConfig({
  integrations: [
    starlight({
      title: 'Encore',
      description:
        'Self-hosted, open-source karaoke: a music library, a party queue, a Stage display and a guest remote, all playing the open .ksong format.',
      logo: { dark: './src/assets/logo-dark.svg', light: './src/assets/logo-light.svg' },
      favicon: '/favicon.svg',
      social: [{ icon: 'github', label: 'GitHub', href: repo }],
      editLink: { baseUrl: `${repo}/edit/main/apps/docs/` },
      customCss: [
        '@fontsource-variable/figtree',
        '@fontsource-variable/bricolage-grotesque',
        './src/styles/theme.css',
      ],
      expressiveCode: { styleOverrides: { borderRadius: 'var(--encore-radius-md)' } },
      sidebar: [
        { label: 'Start here', items: [{ autogenerate: { directory: 'start' } }] },
        { label: 'Guides', items: [{ autogenerate: { directory: 'guides' } }] },
        { label: 'ai-separator CLI', items: [{ autogenerate: { directory: 'ai-separator' } }] },
        { label: 'Reference', items: [{ autogenerate: { directory: 'reference' } }] },
        { label: 'Contributing', items: [{ autogenerate: { directory: 'contributing' } }] },
      ],
    }),
  ],
});
