import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { Cover } from './Cover';
import { Icon } from './Icon';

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
  emptyText = 'Здесь пока пусто.',
}: {
  items: CardItem[];
  to: (item: CardItem) => string;
  onPlay?: (item: CardItem) => void;
  wide?: boolean;
  actions?: (item: CardItem) => ReactNode;
  emptyText?: string;
}) {
  if (!items.length) return <div className="empty-state">{emptyText}</div>;
  return (
    <div className={`grid ${wide ? 'wide' : ''}`}>
      {items.map((item) => (
        <div className="card" key={item.id} data-card="true">
          <div className="card-cover-wrap">
            <Link to={to(item)} aria-label={item.title} tabIndex={-1} className="card-cover-link">
              <Cover path={item.cover_path} alt={item.title} className="card-cover" round={item.round} size="m" />
            </Link>
            {onPlay && (
              <button className="card-play" aria-label={`Включить ${item.title}`} title={`Включить: ${item.title}`} onClick={() => onPlay(item)}>
                <Icon name="play" size={18} />
              </button>
            )}
          </div>
          <Link to={to(item)} className="card-title" title={item.title}>{item.title}</Link>
          <div className="card-sub" title={item.subtitle}>{item.subtitle}</div>
          {item.meta && <div className="card-sub" style={{ marginTop: 3 }} title={item.meta}>{item.meta}</div>}
          {actions && <div className="card-actions">{actions(item)}</div>}
        </div>
      ))}
    </div>
  );
}
