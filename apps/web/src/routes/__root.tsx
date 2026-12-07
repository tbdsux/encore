import { ToastProvider, TooltipProvider } from '@encore/ui';
import type { QueryClient } from '@tanstack/react-query';
import { createRootRouteWithContext, HeadContent, Outlet, Scripts } from '@tanstack/react-router';
import { type ReactNode, useEffect } from 'react';

import appCss from '../styles.css?url';

export const Route = createRootRouteWithContext<{ queryClient: QueryClient }>()({
  head: () => ({
    meta: [
      { charSet: 'utf-8' },
      { name: 'viewport', content: 'width=device-width, initial-scale=1, viewport-fit=cover' },
      { name: 'theme-color', content: '#130b14' },
      {
        name: 'description',
        content: 'Self-hosted karaoke: library, queue, stage and guest remote.',
      },
      { title: 'Encore' },
    ],
    links: [
      { rel: 'stylesheet', href: appCss },
      { rel: 'manifest', href: '/manifest.webmanifest' },
      { rel: 'icon', href: '/icon.svg', type: 'image/svg+xml' },
    ],
  }),
  shellComponent: RootDocument,
  component: Root,
});

/** The HTML document; prerendered once as the static SPA shell. */
function RootDocument({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <head>
        <HeadContent />
      </head>
      <body>
        {children}
        <Scripts />
      </body>
    </html>
  );
}

function Root() {
  useEffect(() => {
    // The worker only exists in the production build (vite.config.ts).
    if (import.meta.env.PROD && 'serviceWorker' in navigator) {
      void navigator.serviceWorker.register('/sw.js');
    }
  }, []);

  return (
    <TooltipProvider>
      <ToastProvider>
        {/* Keeps the app's z-indexes below portaled popups, as Base UI recommends. */}
        <div className="isolate">
          <Outlet />
        </div>
      </ToastProvider>
    </TooltipProvider>
  );
}
