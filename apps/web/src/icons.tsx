import { cn } from '@encore/ui';
import type { ReactNode } from 'react';

// Decorative glyphs; the button around each one carries the label. shortcut: inline paths until an icon set is chosen.
function Glyph({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={cn('size-5 shrink-0', className)}
    >
      {children}
    </svg>
  );
}

type IconProps = { className?: string };

export const PlayIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M7 4.5v15l12.5-7.5z" fill="currentColor" />
  </Glyph>
);
export const PauseIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M8 5v14M16 5v14" strokeWidth="3.5" />
  </Glyph>
);
export const NextIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M5 5v14l10-7z" fill="currentColor" />
    <path d="M19 5v14" />
  </Glyph>
);
export const RestartIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M4 12a8 8 0 1 0 2.4-5.7M4 4v4.5h4.5" />
  </Glyph>
);
export const SearchIcon = (p: IconProps) => (
  <Glyph {...p}>
    <circle cx="11" cy="11" r="6.5" />
    <path d="m20 20-4.2-4.2" />
  </Glyph>
);
export const PlusIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M12 5v14M5 12h14" />
  </Glyph>
);
export const UpIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M12 19V5M6 11l6-6 6 6" />
  </Glyph>
);
export const DownIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M12 5v14M6 13l6 6 6-6" />
  </Glyph>
);
export const TuneIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M4 8h9M19 8h1M4 16h1M11 16h9" />
    <circle cx="16" cy="8" r="2.5" />
    <circle cx="8" cy="16" r="2.5" />
  </Glyph>
);
export const RemoveIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M6 6l12 12M18 6 6 18" />
  </Glyph>
);
export const ScreenIcon = (p: IconProps) => (
  <Glyph {...p}>
    <rect x="3" y="4.5" width="18" height="12" rx="2" />
    <path d="M8.5 20h7" />
  </Glyph>
);
export const PhoneIcon = (p: IconProps) => (
  <Glyph {...p}>
    <rect x="6.5" y="2.5" width="11" height="19" rx="2.5" />
    <path d="M10.5 18.5h3" />
  </Glyph>
);
export const QueueIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M4 6h16M4 12h10M4 18h7M17 15v6l4-3z" />
  </Glyph>
);
export const FolderIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M3.5 6.5a1.5 1.5 0 0 1 1.5-1.5h4l2 2.5h8a1.5 1.5 0 0 1 1.5 1.5v8.5a1.5 1.5 0 0 1-1.5 1.5H5a1.5 1.5 0 0 1-1.5-1.5z" />
  </Glyph>
);
export const MoreIcon = (p: IconProps) => (
  <Glyph {...p}>
    <path d="M5 12h.01M12 12h.01M19 12h.01" strokeWidth="3" />
  </Glyph>
);
