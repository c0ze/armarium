// Scrolling to a section named in the URL's fragment (/admin#pair), in a page
// whose sections appear and grow as their data arrives.

export interface AnchorEnv {
  /** The element to bring into view, or null while it isn't rendered. */
  find(): { scrollIntoView(opts?: ScrollIntoViewOptions): void } | null;
  /** Calls back when the page's layout changes; returns a stop function. */
  onLayout(cb: () => void): () => void;
  /** Calls back when the reader scrolls, types or clicks; returns a stop function. */
  onReader(cb: () => void): () => void;
  /** Calls back once after ms; returns a stop function. */
  after(ms: number, cb: () => void): () => void;
}

/** Brings the element into view now and again whenever the layout above it
 * changes (lists loaded, fonts in), for holdMs or until the reader moves the
 * page themself. Returns a function that stops it. */
export function holdInView(env: AnchorEnv, holdMs = 3000): () => void {
  const stops: (() => void)[] = [];
  let stopped = false;
  const stop = () => {
    if (stopped) return;
    stopped = true;
    for (const s of stops.splice(0)) s();
  };
  const show = () => {
    if (!stopped) env.find()?.scrollIntoView({ block: 'start' });
  };
  stops.push(env.onLayout(show), env.onReader(stop), env.after(holdMs, stop));
  show();
  return stop;
}

/** The browser's AnchorEnv for the element with this id. */
export function domAnchor(id: string): AnchorEnv {
  return {
    find: () => document.getElementById(id),
    onLayout(cb) {
      const ro = new ResizeObserver(() => cb());
      ro.observe(document.body);
      document.fonts?.ready.then(() => cb());
      return () => ro.disconnect();
    },
    onReader(cb) {
      const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const;
      for (const e of events) addEventListener(e, cb, { passive: true });
      return () => {
        for (const e of events) removeEventListener(e, cb);
      };
    },
    after(ms, cb) {
      const t = setTimeout(cb, ms);
      return () => clearTimeout(t);
    },
  };
}
