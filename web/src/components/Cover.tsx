import { useState } from 'react';
import { coverUrl } from '../api/client';
import { Icon } from './Icon';

export function Cover({
  path,
  alt,
  className = '',
  round = false,
  size,
}: {
  path?: string;
  alt: string;
  className?: string;
  round?: boolean;
  size?: 's' | 'm' | 'l';
}) {
  const [broken, setBroken] = useState(false);
  const url = path && !broken ? coverUrl(path, size) : undefined;
  return url ? (
    <img
      src={url}
      alt={alt}
      className={`${className} ${round ? 'round' : ''}`.trim()}
      onError={() => setBroken(true)}
      loading="lazy"
      decoding="async"
    />
  ) : (
    <div
      className={`${className} ${round ? 'round' : ''}`.trim()}
      aria-label={alt}
      role="img"
      style={{
        display: 'grid', placeItems: 'center', background: 'var(--bg-panel)',
        color: 'var(--accent)', opacity: 0.85, flexShrink: 0,
      }}
    >
      <Icon name="music" size={22} />
    </div>
  );
}
