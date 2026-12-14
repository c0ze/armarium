import { describe, expect, it } from 'vitest';
import { chapterFromPath, parseFontSize, parseLocator, progressFor, scrollFraction } from './reading';

describe('reading helpers', () => {
  it('parses locators defensively', () => {
    expect(parseLocator('{"chapter":3,"scroll":0.4}')).toEqual({ chapter: 3, scroll: 0.4 });
    expect(parseLocator('{"chapter":3,"scroll":7}')).toEqual({ chapter: 3, scroll: 1 });
    expect(parseLocator('')).toBeNull();
    expect(parseLocator('{"chapter":-1}')).toBeNull();
  });
  it('reads the chapter from iframe paths', () => {
    expect(chapterFromPath('/read/12/chapter/4', 12)).toBe(4);
    expect(chapterFromPath('/read/13/chapter/4', 12)).toBeNull();
    expect(chapterFromPath('/read/12/res/4', 12)).toBeNull();
  });
  it('marks read only at the end of the last chapter', () => {
    expect(progressFor(0, 10, 0.5)).toMatchObject({ page: 1, status: 'reading' });
    expect(progressFor(9, 10, 0.5)).toMatchObject({ page: 9, status: 'reading' });
    expect(progressFor(9, 10, 0.99)).toMatchObject({ page: 10, status: 'read' });
    expect(progressFor(0, 1, 0.1)).toMatchObject({ page: 0, status: 'reading' });
  });
  it('computes scroll fraction and clamps font size', () => {
    expect(scrollFraction(0, 0)).toBe(1);
    expect(scrollFraction(0, -10)).toBe(1);
    expect(scrollFraction(-300, 600)).toBe(0.5);
    expect(scrollFraction(900, 600)).toBe(1);
    expect(parseFontSize(null)).toBe(1.1);
    expect(parseFontSize('not-a-number')).toBe(1.1);
    expect(parseFontSize('0.1')).toBe(0.8);
    expect(parseFontSize('9')).toBe(2);
    expect(parseFontSize('1.4')).toBe(1.4);
  });
});
