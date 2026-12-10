// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { sanitizeMermaidSvg, sanitizeSvg } from './svgSanitize';

describe('sanitizeSvg', () => {
  it('strips active elements, foreignObject, event handlers, script URLs, and dangerous animate/set', () => {
    const dirty = [
      '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" onload="alert(1)">',
      '<script>alert(1)</script>',
      '<foreignObject><div>html</div></foreignObject>',
      '<a href="java&#x09;script:alert(1)" xlink:href="javascript:alert(2)"><rect width="10" height="10" onclick="evil()"/></a>',
      '<image href="data:image/png;base64,AAAA" />',
      '<image href="data:text/html;base64,AAAA" />',
      '<set attributeName="href" to="javascript:alert(1)" />',
      '<animate attributeName="onload" to="alert(1)" />',
      '<animate attributeName="opacity" from="0" to="1" />',
      '</svg>',
    ].join('');

    const clean = sanitizeSvg(dirty);
    const doc = new DOMParser().parseFromString(clean, 'image/svg+xml');
    const root = doc.documentElement;

    expect(doc.querySelector('parsererror')).toBeNull();
    expect(doc.querySelector('script')).toBeNull();
    expect(doc.querySelector('foreignObject')).toBeNull();
    expect(doc.querySelector('set')).toBeNull();
    expect(root.getAttribute('onload')).toBeNull();

    const link = doc.querySelector('a');
    expect(link).not.toBeNull();
    expect(link?.getAttribute('href')).toBeNull();
    expect(link?.getAttribute('xlink:href')).toBeNull();
    expect(link?.querySelector('rect')?.getAttribute('onclick')).toBeNull();

    const animates = Array.from(doc.querySelectorAll('animate'));
    expect(animates.map((element) => element.getAttribute('attributeName'))).toEqual(['opacity']);

    const images = Array.from(doc.querySelectorAll('image'));
    expect(images.map((element) => element.getAttribute('href'))).toEqual([
      'data:image/png;base64,AAAA',
      null,
    ]);
  });

  it('throws on invalid XML or non-svg root', () => {
    expect(() => sanitizeSvg('<div>not svg</div>')).toThrow('invalid svg');
    expect(() => sanitizeSvg('<svg><unclosed></svg>')).toThrow('invalid svg');
  });
});

describe('sanitizeMermaidSvg', () => {
  it('keeps foreignObject labels while stripping active elements and event handlers inside them', () => {
    const dirty =
      '<svg><g><foreignObject><div onclick="x()">Label<script>evil()</script></div></foreignObject></g></svg>';
    const clean = sanitizeMermaidSvg(dirty);
    expect(clean).toContain('<foreignObject>');
    expect(clean).toContain('Label');
    expect(clean).not.toContain('<script');
    expect(clean).not.toContain('onclick');
  });

  it('throws when input is not a single svg element', () => {
    expect(() => sanitizeMermaidSvg('<div>nope</div>')).toThrow('invalid svg');
    expect(() => sanitizeMermaidSvg('<svg></svg><svg></svg>')).toThrow('invalid svg');
  });
});
