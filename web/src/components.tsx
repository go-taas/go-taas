// Shared presentational components used across console pages.

import {
  Component,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ErrorInfo,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { Check, Copy, DotsThreeVertical, WarningCircle, X } from '@phosphor-icons/react';
import { navigate } from './router';
import { useI18n } from './i18n';

export function Dialog({
  title,
  onClose,
  children,
  testId,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  testId?: string;
}) {
  return (
    <div
      className="dialog-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="dialog" data-testid={testId}>
        <h2>{title}</h2>
        {children}
      </div>
    </div>
  );
}

// Avatar renders the user's real avatar image, falling back to the
// username's initial when no avatar is set. It is used anywhere the
// console shows who the caller is.
export function Avatar({
  avatar,
  name,
  size = 32,
  testId,
}: {
  avatar?: string;
  name?: string;
  size?: number;
  testId?: string;
}) {
  const initial = (name || '?').trim().charAt(0).toUpperCase() || '?';
  const style = { width: size, height: size };
  if (avatar) {
    return (
      <img
        src={avatar}
        alt={name || 'avatar'}
        className="avatar"
        data-testid={testId}
        style={{ ...style, borderRadius: '50%', objectFit: 'cover' }}
      />
    );
  }
  return (
    <span
      className="avatar avatar-initial"
      data-testid={testId}
      aria-hidden="true"
      style={{ ...style, borderRadius: '50%' }}
    >
      {initial}
    </span>
  );
}

export function StateBadge({ state }: { state: string }) {
  const { tEnum } = useI18n();
  return (
    <span className={`badge ${state}`} data-testid={`state-badge-${state}`}>
      {tEnum('state', state)}
    </span>
  );
}

/**
 * StatusError renders the failure reason of a job as a small icon instead of
 * a line of raw error text in the status cell. The message is exposed through
 * a hover/focus tooltip and as the icon's accessible name, so the table keeps
 * its row height while the reason stays one gesture away.
 */
export function StatusError({ message, testId }: { message?: string; testId?: string }) {
  const text = (message || '').trim();
  const anchor = useRef<HTMLSpanElement>(null);
  const [tip, setTip] = useState<{ left: number; top: number; below: boolean } | null>(null);

  // A table cell can sit inside a horizontally scrolling panel, whose
  // overflow would clip an absolutely positioned tooltip. Rendering the tip
  // into document.body keeps the whole message readable; opening it from the
  // icon's viewport rectangle keeps it attached to the icon.
  const show = () => {
    const rect = anchor.current?.getBoundingClientRect();
    if (!rect) return;
    const below = rect.top < 96;
    setTip({
      left: Math.min(Math.max(rect.left + rect.width / 2, 168), window.innerWidth - 168),
      top: below ? rect.bottom + 8 : rect.top - 8,
      below,
    });
  };
  const hide = () => setTip(null);

  useEffect(() => {
    if (!tip) return undefined;
    const close = () => setTip(null);
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    return () => {
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
    };
  }, [tip]);

  if (!text) return null;
  return (
    <>
      <span
        ref={anchor}
        className="status-error"
        role="img"
        tabIndex={0}
        aria-label={text}
        data-tip={text}
        data-testid={testId}
        onMouseEnter={show}
        onMouseLeave={hide}
        onFocus={show}
        onBlur={hide}
      >
        <WarningCircle size={16} weight="fill" aria-hidden="true" />
      </span>
      {tip &&
        createPortal(
          <span
            className={`status-error-tooltip${tip.below ? ' below' : ''}`}
            role="tooltip"
            style={{ left: tip.left, top: tip.top }}
          >
            {text}
          </span>,
          document.body,
        )}
    </>
  );
}

export function CopyButton({ text, label }: { text: string; label?: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  return (
    <button
      className="secondary"
      data-testid="copy-button"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
        } catch {
          // Clipboard API may be unavailable (insecure context); the text
          // remains selectable as a fallback.
        }
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      }}
    >
      {copied ? t('common.copied') : (label ?? t('common.copy'))}
    </button>
  );
}

/**
 * InlineCopyButton is the icon-sized sibling of CopyButton: a small copy
 * affordance for a table cell, where a labelled button would dominate the
 * column. It shows a check for a moment after copying and carries the label as
 * both its tooltip and its accessible name.
 */
export function InlineCopyButton({
  text,
  label,
  testId,
}: {
  text: string;
  label: string;
  testId?: string;
}) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current);
    },
    [],
  );
  return (
    <button
      type="button"
      className="icon-button"
      data-testid={testId ?? 'inline-copy'}
      title={copied ? t('common.copied') : label}
      aria-label={copied ? t('common.copied') : label}
      onClick={async (e) => {
        // The row may itself be clickable (a model opens its detail page);
        // copying must not navigate.
        e.stopPropagation();
        try {
          await navigator.clipboard.writeText(text);
        } catch {
          // Clipboard API may be unavailable (insecure context); the text
          // stays selectable, so the operation still has a manual fallback.
        }
        setCopied(true);
        if (timer.current) clearTimeout(timer.current);
        timer.current = setTimeout(() => setCopied(false), 1500);
      }}
    >
      {copied ? <Check size={14} weight="bold" aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
    </button>
  );
}

/** RowAction is one entry of a RowActionsMenu. */
export interface RowAction {
  /** key is the stable React key and the data-testid suffix. */
  key: string;
  label: string;
  onClick: () => void;
  /** danger marks a destructive action, rendered in the danger colour. */
  danger?: boolean;
  /**
   * group separates the menu into blocks. Actions in the same group are drawn
   * together, and a separator is inserted where the group changes — which is
   * what keeps "who is this account" actions apart from "what may it do".
   */
  group?: string;
  /**
   * disabled greys the item out. A menu entry that cannot run right now still
   * belongs in the list: hiding it makes the row look like the capability does
   * not exist, while a disabled entry plus `title` explains why.
   */
  disabled?: boolean;
  /** title is the tooltip, typically the reason a disabled item is disabled. */
  title?: string;
}

/**
 * RowActionsMenu collapses a row's actions into one overflow menu.
 *
 * A directory row carries several unrelated actions — place the account in an
 * organization, grant or revoke the administrator role, disable it, delete it —
 * and rendering them all as inline links makes the last column the widest thing
 * on the page and the destructive one indistinguishable from the rest. One
 * button per row, with the actions grouped and the destructive ones marked,
 * keeps the table scannable and puts a deliberate step in front of deletion.
 */
export function RowActionsMenu({
  actions,
  label,
  testId,
}: {
  actions: RowAction[];
  /** label is the trigger's accessible name ("Actions for alice"). */
  label: string;
  testId?: string;
}) {
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLUListElement>(null);

  // place computes the menu's viewport coordinates from the trigger. The menu
  // is rendered in a portal on document.body, so no ancestor's overflow can
  // clip it: a scroll container (a wide table, a panel) would otherwise cut
  // the popover off and, worse, make its scroll box grow a scrollbar.
  const place = useCallback(() => {
    const button = trigger.current;
    if (!button) return;
    const rect = button.getBoundingClientRect();
    const gap = 6;
    const viewportPadding = 8;
    const menuWidth = menu.current?.offsetWidth ?? 200;
    const menuHeight = menu.current?.offsetHeight ?? 0;
    const right = Math.min(
      Math.max(viewportPadding, rect.right - menuWidth),
      window.innerWidth - menuWidth - viewportPadding,
    );
    const spaceBelow = window.innerHeight - rect.bottom;
    const openUp = menuHeight > 0 && spaceBelow < menuHeight + gap && rect.top > menuHeight + gap;
    const top = openUp ? rect.top - menuHeight - gap : rect.bottom + gap;
    setPosition({ top: Math.max(viewportPadding, top), left: Math.max(viewportPadding, right) });
  }, []);

  // Position after the menu exists: offsetWidth/offsetHeight are only known
  // once it is in the DOM, and a layout effect avoids a visible jump.
  useLayoutEffect(() => {
    if (open) place();
  }, [open, place]);

  useEffect(() => {
    if (!open) return;
    // Close on an outside click or Escape; reposition on scroll/resize so the
    // menu keeps pointing at its trigger.
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node;
      if (trigger.current?.contains(target) || menu.current?.contains(target)) return;
      setOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    const reposition = () => place();
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    window.addEventListener('scroll', reposition, true);
    window.addEventListener('resize', reposition);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('scroll', reposition, true);
      window.removeEventListener('resize', reposition);
    };
  }, [open, place]);

  if (actions.length === 0) return null;

  return (
    <div className="row-actions">
      <button
        ref={trigger}
        type="button"
        className="icon-button"
        data-testid={testId ?? 'row-actions'}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={label}
        title={label}
        onClick={() => setOpen((v) => !v)}
      >
        <DotsThreeVertical size={18} weight="bold" aria-hidden="true" />
      </button>
      {open &&
        createPortal(
          <ul
            ref={menu}
            className="row-actions-menu"
            role="menu"
            data-testid={testId ? `${testId}-menu` : 'row-actions-menu'}
            style={
              position
                ? { position: 'fixed', top: position.top, left: position.left, right: 'auto' }
                : { position: 'fixed', visibility: 'hidden' }
            }
          >
            {actions.map((action, i) => {
              const previous = i > 0 ? actions[i - 1].group : undefined;
              const separator = i > 0 && action.group !== previous;
              return (
                <li key={action.key} role="none" className={separator ? 'row-actions-separator' : undefined}>
                  <button
                    type="button"
                    role="menuitem"
                    className={action.danger ? 'row-actions-item danger' : 'row-actions-item'}
                    data-testid={`${action.key}`}
                    disabled={action.disabled}
                    title={action.title}
                    onClick={() => {
                      setOpen(false);
                      action.onClick();
                    }}
                  >
                    {action.label}
                  </button>
                </li>
              );
            })}
          </ul>,
          document.body,
        )}
    </div>
  );
}

export function ErrorBanner({ message }: { message: string }) {
  return (
    <div className="error-banner" data-testid="error-banner" role="alert">
      {message}
    </div>
  );
}

// Toast is a success banner that clears itself after a few seconds and can
// also be dismissed explicitly. Every action that reports a result uses it so
// a confirmation never piles up or hides the next one.
export function Toast({
  message,
  onDismiss,
  duration = 3000,
  testId = 'toast',
}: {
  message: string;
  onDismiss: () => void;
  duration?: number;
  testId?: string;
}) {
  const { t } = useI18n();
  // The consumer usually passes an inline callback, so keep the latest one in
  // a ref: an unrelated re-render must not restart the dismissal timer.
  const dismissRef = useRef(onDismiss);
  useEffect(() => {
    dismissRef.current = onDismiss;
  }, [onDismiss]);
  useEffect(() => {
    if (!message) return;
    const timer = window.setTimeout(() => dismissRef.current(), duration);
    return () => window.clearTimeout(timer);
  }, [message, duration]);
  if (!message) return null;
  return (
    <div className="success-banner toast" data-testid={testId} role="status">
      <span className="toast-message">{message}</span>
      <button
        type="button"
        className="toast-close"
        data-testid={`${testId}-close`}
        aria-label={t('common.close')}
        title={t('common.close')}
        onClick={onDismiss}
      >
        <X size={14} weight="bold" aria-hidden="true" />
      </button>
    </div>
  );
}

export function Pagination({
  offset,
  limit,
  total,
  onPageChange,
}: {
  offset: number;
  limit: number;
  total: number;
  onPageChange: (offset: number) => void;
}) {
  const { t } = useI18n();
  const page = Math.floor(offset / limit) + 1;
  const pages = Math.max(1, Math.ceil(total / limit));
  return (
    <div className="pagination" data-testid="pagination">
      <span>{t('common.pageOf', { page, pages, total })}</span>
      <button
        className="secondary"
        disabled={offset <= 0}
        onClick={() => onPageChange(Math.max(0, offset - limit))}
        data-testid="prev-page"
      >
        {t('common.previous')}
      </button>
      <button
        className="secondary"
        disabled={offset + limit >= total}
        onClick={() => onPageChange(offset + limit)}
        data-testid="next-page"
      >
        {t('common.next')}
      </button>
    </div>
  );
}

/**
 * Breadcrumb is the trail above a sub-page that lives under a list page.
 * The last item is the current page and is not a link.
 */
export function Breadcrumb({
  items,
  testId = 'breadcrumb',
}: {
  items: { label: string; to?: string }[];
  testId?: string;
}) {
  return (
    <nav className="breadcrumb" aria-label="Breadcrumb" data-testid={testId}>
      {items.map((item, i) => {
        const last = i === items.length - 1;
        return (
          <span key={`${item.label}-${i}`} className="breadcrumb-item">
            {i > 0 && (
              <span className="breadcrumb-separator" aria-hidden="true">
                /
              </span>
            )}
            {item.to && !last ? (
              <a
                href={item.to}
                onClick={(e) => {
                  e.preventDefault();
                  navigate(item.to!);
                }}
              >
                {item.label}
              </a>
            ) : (
              <span aria-current={last ? 'page' : undefined}>{item.label}</span>
            )}
          </span>
        );
      })}
    </nav>
  );
}

export function BackLink({ to, label }: { to: string; label: string }) {
  return (
    <a
      href={to}
      className="back-link"
      onClick={(e) => {
        e.preventDefault();
        navigate(to);
      }}
    >
      ← {label}
    </a>
  );
}

// usePolling re-runs an async callback on an interval until the component
// unmounts or stop() is called. Used by the service detail page to follow
// pending → deploying → running transitions (FR3.3).
export function usePolling(callback: () => void, intervalMs: number, active: boolean) {
  useEffect(() => {
    if (!active) return;
    const id = setInterval(callback, intervalMs);
    return () => clearInterval(id);
  }, [callback, intervalMs, active]);
}

// ErrorFallback is the translated fallback of the page error boundary.
function ErrorFallback({
  title,
  message,
  onRetry,
}: {
  title?: string;
  message: string;
  onRetry: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="page-error" role="alert" data-testid="page-error">
      <h2>{title || t('common.errorTitle')}</h2>
      <p className="muted">{message}</p>
      <div className="header-actions">
        <button className="secondary" onClick={onRetry}>
          {t('common.tryAgain')}
        </button>
        <button className="primary" onClick={() => window.location.reload()}>
          {t('common.reload')}
        </button>
      </div>
    </div>
  );
}

// ErrorBoundary keeps a single failing page from blanking the whole
// console: React unmounts the entire root when a render throws with no
// boundary above it, which used to leave an empty page. The fallback keeps
// the shell usable (navigation still works) and offers a reload.
export class ErrorBoundary extends Component<
  { children: ReactNode; title?: string },
  { error: Error | null }
> {
  state: { error: Error | null } = { error: null };

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    // Surface the component stack for debugging without crashing the app.
    console.error('console page error:', error, info.componentStack);
  }

  render() {
    if (this.state.error) {
      return (
        <ErrorFallback
          title={this.props.title}
          message={this.state.error.message}
          onRetry={() => this.setState({ error: null })}
        />
      );
    }
    return this.props.children;
  }
}
