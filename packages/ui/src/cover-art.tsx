import { cn } from './cn';

export type CoverArtProps = {
  /** Cover art URL. */
  src?: string;
  /** Shown until `src` loads, and instead of it when it doesn't: a `data:` URL, which always loads. */
  fallback?: string;
  className?: string;
};

/** A song's cover picture. Decorative: what is around it names the song. */
export function CoverArt({ src, fallback, className }: CoverArtProps) {
  return (
    <img
      src={src ?? fallback}
      alt=""
      loading="lazy"
      onError={({ currentTarget: img }) => {
        if (fallback && img.getAttribute('src') !== fallback) img.src = fallback;
      }}
      style={fallback ? { background: `center / cover url("${fallback}")` } : undefined}
      className={cn('object-cover', className)}
    />
  );
}
