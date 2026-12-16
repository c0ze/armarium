// Tells the views that show counts and library lists that the catalogue
// changed under them: after Settings → Save and restart, and when the scan
// that follows it finishes. They reload what they show.

export const catalog = $state({ version: 0 });

export function catalogChanged() {
  catalog.version++;
}
