import { describe, expect, it } from 'vitest';
import { holdInView, type AnchorEnv } from './anchor';

function fakeEnv() {
  let rendered = false;
  let scrolls = 0;
  const layout: (() => void)[] = [];
  const reader: (() => void)[] = [];
  const timers: (() => void)[] = [];
  const env: AnchorEnv = {
    find: () => (rendered ? { scrollIntoView: () => void scrolls++ } : null),
    onLayout: (cb) => (layout.push(cb), () => layout.splice(layout.indexOf(cb), 1)),
    onReader: (cb) => (reader.push(cb), () => reader.splice(reader.indexOf(cb), 1)),
    after: (_ms, cb) => (timers.push(cb), () => timers.splice(timers.indexOf(cb), 1)),
  };
  return {
    env,
    render: () => (rendered = true),
    relayout: () => [...layout].forEach((cb) => cb()),
    touch: () => [...reader].forEach((cb) => cb()),
    expire: () => [...timers].forEach((cb) => cb()),
    get scrolls() { return scrolls; },
    get listening() { return layout.length + reader.length + timers.length; },
  };
}

describe('holdInView', () => {
  it('scrolls once the section is rendered and again as the page above it grows', () => {
    const f = fakeEnv();
    holdInView(f.env);
    expect(f.scrolls).toBe(0); // not rendered yet
    f.render();
    f.relayout();
    expect(f.scrolls).toBe(1);
    f.relayout(); // the token list arrived above it
    expect(f.scrolls).toBe(2);
  });

  it('lets go when the reader moves the page', () => {
    const f = fakeEnv();
    f.render();
    holdInView(f.env);
    expect(f.scrolls).toBe(1);
    f.touch();
    f.relayout();
    expect(f.scrolls).toBe(1);
    expect(f.listening).toBe(0);
  });

  it('lets go after its time', () => {
    const f = fakeEnv();
    f.render();
    holdInView(f.env);
    f.expire();
    f.relayout();
    expect(f.scrolls).toBe(1);
    expect(f.listening).toBe(0);
  });

  it('stops when asked', () => {
    const f = fakeEnv();
    f.render();
    const stop = holdInView(f.env);
    stop();
    f.relayout();
    expect(f.scrolls).toBe(1);
  });
});
