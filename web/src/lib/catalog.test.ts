import { describe, expect, it } from 'vitest';
import { catalog, catalogChanged } from './catalog.svelte';

describe('catalogChanged', () => {
  it('moves the version the sidebar and library list reload on', () => {
    const before = catalog.version;
    catalogChanged();
    catalogChanged();
    expect(catalog.version).toBe(before + 2);
  });
});
