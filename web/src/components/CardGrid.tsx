import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Cover } from './Cover';

export interface CardItem {
  id: string;
  title: string;
  subtitle: string;
  cover_path?: string;
  round?: boolean;
  meta?: string;
}

export function CardGrid({
  items,
  to,
  onPlay,
  wide = false,
  actions,
}: {
  items: CardItem[];
  to: (item: CardItem) => string;
  onPlay?: (item: CardItem) => void;
  wide?: boolean;
  actions?: (item: CardItem) => ReactNode;
}) {
  if (!items.length) return <div className="empty-state">Nothing here yet.</div>;
  return (
    <div className={`grid ${wide ? 'wide' : ''}`}>
      {items.map((item) => (
        <div className="card" key={item.id}>
          <div className="card-cover-wrap">
            <Link to={to(item)} aria-label={item.title}>
              <Cover path={item.cover_path} alt={item.title} className="card-cover" round={item.round} />
            </Link>
            {onPlay && (
              <button className="card-play" aria-label={`Play ${item.title}`} onClick={() => onPlay(item)}>▶</button>
            )}
          </div>
          <Link to={to(item)} className="card-title" title={item.title}>{item.title}</Link>
          <div className="card-sub" title={item.subtitle}>{item.subtitle}</div>
          {item.meta && <div className="card-sub" style={{ marginTop: 4 }}>{item.meta}</div>}
          {actions && <div className="row" style={{ marginTop: 8 }}>{actions(item)}</div>}
        </div>
      ))}
    </div>
  );
}
