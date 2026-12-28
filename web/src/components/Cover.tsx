import { useState } from 'react';
import { coverUrl } from '../api/client';
import { Icon } from './Icon';

export function Cover({
  path,
  alt,
  className = '',
  round = false,
}: {
  path?: string;
  alt: string;
  className?: string;
  round?: boolean;
}) {
  const [broken, setBroken] = useState(false);
  const url = path && !broken ? coverUrl(path) : undefined;
  return url ? (
    <img src={url} alt={alt} className={`${className} ${round ? 'round' : ''}`.trim()} onError={() => setBroken(true)} loading="lazy" />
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
