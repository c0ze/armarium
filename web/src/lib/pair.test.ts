import { describe, expect, it, vi } from 'vitest';
import qrcode from 'qrcode-generator';
import { ApiError, type Token } from './api';
import { canPair, createPairToken, deviceSlug, isLoopback, isPrivateHost, pairBase, pairLink, pairTokenName, qrPath, readDeviceChoice } from './pair';

const secret = 'Ab-_' + 'x'.repeat(39);

describe('pairLink', () => {
  it('encodes the catalogue URL once, after a single trailing slash is trimmed', () => {
    const link = pairLink('skrivist-books://pair', 'https://armarium.example/', secret);
    expect(link.startsWith('skrivist-books://pair#opds=https%3A%2F%2F')).toBe(true);
    expect(link).not.toContain('%253A');
    expect(new URLSearchParams(link.split('#')[1]).get('opds')).toBe(
      `https://armarium.example/opds/t/${secret}/v1.2/catalog`,
    );
  });

  it("builds the native apps' own links, which their QR scanners and deep links take", () => {
    expect(pairLink('skrivist-books://pair', 'http://192.168.1.5:8580', 's3cr3t')).toBe(
      'skrivist-books://pair#opds=' + encodeURIComponent('http://192.168.1.5:8580/opds/t/s3cr3t/v1.2/catalog'),
    );
    expect(pairLink('skrivist-comics://pair', 'https://a.example', 's3cr3t')).toBe(
      'skrivist-comics://pair#opds=' + encodeURIComponent('https://a.example/opds/t/s3cr3t/v1.2/catalog'),
    );
  });

  it('never names a skriv.ist web address', () => {
    for (const app of ['skrivist-books://pair', 'skrivist-comics://pair']) {
      expect(pairLink(app, 'https://armarium.example', secret)).not.toMatch(/skriv\.ist/);
    }
  });
});

describe('pairBase', () => {
  const phone = { desktop: false };
  const desktop = { desktop: true };
  const home = { publicUrl: 'http://192.168.122.160:8580', localUrl: 'http://127.0.0.1:8580' };
  it('gives the desktop readers this computer’s own address when the server sends one', () => {
    expect(pairBase(desktop, home, 'http://127.0.0.1:8580')).toBe('http://127.0.0.1:8580');
  });
  it('keeps public_url for phones', () => {
    expect(pairBase(phone, home, 'http://127.0.0.1:8580')).toBe('http://192.168.122.160:8580');
  });
  it('falls back to public_url, then this page, without a local address', () => {
    expect(pairBase(desktop, { publicUrl: 'https://armarium.example.com' }, 'http://nas:8580')).toBe('https://armarium.example.com');
    expect(pairBase(desktop, { publicUrl: '' }, 'http://nas:8580')).toBe('http://nas:8580');
    expect(pairBase(phone, { publicUrl: '' }, 'http://nas:8580')).toBe('http://nas:8580');
  });
});

describe('canPair', () => {
  it('lets the desktop apps use any address', () => {
    expect(canPair({ desktop: true }, 'http://8.8.8.8:8580')).toBe(true);
  });

  it('lets the phone apps use HTTPS, or plain HTTP to a private address', () => {
    expect(canPair({ desktop: false }, 'https://armarium.example.com')).toBe(true);
    expect(canPair({}, 'http://192.168.1.10:8580')).toBe(true);
    expect(canPair({}, 'http://nas.tail1234.ts.net:8580')).toBe(true);
    expect(canPair({}, 'http://armarium.example.com')).toBe(false);
  });
});

describe('isPrivateHost', () => {
  // The http cases of skrivist-native's contracts/pairing/url-policy.json:
  // needs-confirmation is private, insecure is not.
  const privateHosts = [
    'http://10.0.0.1/', 'http://10.255.255.255:8580/opds', 'http://172.16.0.1/', 'http://172.31.255.254/',
    'http://192.168.1.10:8580/opds/v1.2/catalog', 'http://100.64.0.1/', 'http://100.127.255.255/',
    'http://169.254.10.20/', 'http://127.0.0.1:8580/', 'http://127.1.2.3/', 'http://[fd7a::1]:8580/',
    'http://[fc00::1]/', 'http://[fd7a:115c:a1e0::1]/', 'http://[fd7a:0::1]:8580/', 'http://[fe80::1]/',
    'http://[febf::1]/', 'http://[::1]:8580/', 'http://[::ffff:192.168.1.10]/', 'http://localhost:8580/',
    'http://LOCALHOST/', 'http://x.local/', 'http://armarium.local:8580/opds', 'http://NAS.Local/',
    'http://foo.ts.net/', 'http://nas.tail1234.ts.net:8580/', 'http://foo.ts.net./x', 'http://bücher.local/',
    'http://xn--bcher-kva.local/',
  ];
  const publicHosts = [
    'http://8.8.8.8/', 'http://example.com/', 'http://notts.net/', 'http://ts.net/', 'http://evil.ts.net.example.com/',
    'http://local/', 'http://xlocal/', 'http://localhost.example.com/', 'http://100.128.0.1/', 'http://100.63.255.255/',
    'http://172.32.0.1/', 'http://172.15.0.1/', 'http://192.169.0.1/', 'http://169.255.0.1/', 'http://11.0.0.1/',
    'http://[2001:db8::1]/', 'http://[fec0::1]/', 'http://[::2]/', 'http://[::ffff:8.8.8.8]/',
    'http://127.0.0.1.example.com/', 'http://bücher.example/',
  ];

  it.each(privateHosts)('%s is private', (u) => expect(isPrivateHost(u)).toBe(true));
  it.each(publicHosts)('%s is not', (u) => expect(isPrivateHost(u)).toBe(false));

  it('is false for text that is not a URL', () => {
    expect(isPrivateHost('not a url')).toBe(false);
  });
});

describe('pairTokenName', () => {
  it('names the reader and the device, with zero-padded local 24-hour time', () => {
    expect(pairTokenName('comics', 'phone', new Date(2026, 0, 5, 9, 7))).toBe('comics-phone-2026-01-05-0907');
    expect(pairTokenName('books', 'iphone', new Date(2026, 9, 4, 15, 32))).toBe('books-iphone-2026-10-04-1532');
  });

  it('stays within the 64-character token name limit, retry suffix included', () => {
    const name = pairTokenName('comics', deviceSlug('x'.repeat(200)), new Date(2026, 9, 4, 15, 32));
    expect((name + '-2').length).toBeLessThanOrEqual(64);
  });
});

describe('deviceSlug', () => {
  it('turns a device label into a token-name part', () => {
    expect(deviceSlug('iPhone')).toBe('iphone');
    expect(deviceSlug("  Arda's Pixel 8 Pro! ")).toBe('arda-s-pixel-8-pro');
    expect(deviceSlug('Galaxy Tab S9')).toBe('galaxy-tab-s9');
  });

  it('falls back to phone when nothing usable is left', () => {
    expect(deviceSlug('')).toBe('phone');
    expect(deviceSlug('  !!  ')).toBe('phone');
    expect(deviceSlug('日本語')).toBe('phone');
  });

  it('cuts long names without leaving a trailing dash', () => {
    const s = deviceSlug('a'.repeat(30) + ' ' + 'b'.repeat(30));
    expect(s.length).toBeLessThanOrEqual(32);
    expect(s.endsWith('-')).toBe(false);
  });
});

describe('qrPath', () => {
  it('draws the generator matrix inside a 4-module quiet zone, version chosen automatically', () => {
    const long = pairLink('skrivist-comics://pair', 'https://' + 'a'.repeat(253), secret);
    const q = qrPath(long);
    const ref = qrcode(0, 'M');
    ref.addData(long, 'Byte');
    ref.make();
    const n = ref.getModuleCount();
    expect(n).toBe(77); // version 15 for this 372-byte payload
    expect(q.size).toBe(n + 8);
    const squares = [...q.d.matchAll(/M(\d+) (\d+)h1v1h-1z/g)].map((m) => [+m[1], +m[2]]);
    const dark: number[][] = [];
    for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (ref.isDark(r, c)) dark.push([c + 4, r + 4]);
    expect(squares).toEqual(dark);
    expect(q.d).not.toContain('style');
  });

  it('throws an Error when the data does not fit', () => {
    expect(() => qrPath('x'.repeat(3000))).toThrow(Error);
  });
});

describe('isLoopback', () => {
  it('spots addresses a phone cannot reach', () => {
    expect(isLoopback('http://127.0.0.1:8580')).toBe(true);
    expect(isLoopback('http://[::1]:8580')).toBe(true);
    expect(isLoopback('http://localhost:8580')).toBe(true);
    expect(isLoopback('https://armarium.example')).toBe(false);
  });
});

describe('createPairToken', () => {
  const now = new Date(2026, 9, 4, 15, 32);
  const made = (name: string) => ({ token: { id: 1, name, createdAt: 0, lastUsedAt: null } as Token, secret: 's' });

  it('names the token after the reader, the device and the minute', async () => {
    const create = vi.fn(async (name: string) => made(name));
    await createPairToken('comics', 'android', now, create);
    expect(create.mock.calls).toEqual([['comics-android-2026-10-04-1532']]);
  });

  it('retries once with -2 when the name is taken', async () => {
    const create = vi.fn(async (name: string) => made(name));
    create.mockRejectedValueOnce(new ApiError(409, 'a token with that name exists'));
    const r = await createPairToken('comics', 'phone', now, create);
    expect(create.mock.calls).toEqual([['comics-phone-2026-10-04-1532'], ['comics-phone-2026-10-04-1532-2']]);
    expect(r.token.name).toBe('comics-phone-2026-10-04-1532-2');
  });

  it('gives up after the second conflict', async () => {
    const create = vi.fn(async (_: string) => {
      throw new ApiError(409, 'a token with that name exists');
    });
    await expect(createPairToken('comics', 'phone', now, create)).rejects.toThrow('exists');
    expect(create).toHaveBeenCalledTimes(2);
  });

  it('does not retry other errors', async () => {
    const create = vi.fn(async (_: string) => {
      throw new ApiError(500, 'x');
    });
    await expect(createPairToken('comics', 'phone', now, create)).rejects.toThrow('x');
    expect(create).toHaveBeenCalledTimes(1);
  });
});

describe('readDeviceChoice', () => {
  it('restores a saved choice', () => {
    expect(readDeviceChoice('{"device":"Other","other":"Pixel 8"}')).toEqual({ device: 'Other', other: 'Pixel 8' });
    expect(readDeviceChoice('{"device":"iPad"}')).toEqual({ device: 'iPad', other: '' });
  });

  it('falls back to iPhone for anything missing or malformed', () => {
    for (const raw of [null, '', 'not json', 'null', '42', '[]', '{"device":"Toaster"}', '{"device":7,"other":42}']) {
      const c = readDeviceChoice(raw);
      expect(['iPhone', 'Other', 'iPad', 'Android']).toContain(c.device);
      expect(typeof c.other).toBe('string');
    }
    expect(readDeviceChoice('null')).toEqual({ device: 'iPhone', other: '' });
    expect(readDeviceChoice('{"device":"Other","other":42}')).toEqual({ device: 'Other', other: '' });
  });
});
