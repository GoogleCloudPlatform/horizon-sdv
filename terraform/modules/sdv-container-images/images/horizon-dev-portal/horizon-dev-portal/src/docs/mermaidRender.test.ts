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
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderMermaidSvg } from './mermaidRender';

const { initialize, render, sanitizeMermaidSvg } = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(),
  sanitizeMermaidSvg: vi.fn((svg: string) => `clean:${svg}`),
}));

vi.mock('mermaid', () => ({
  default: {
    initialize,
    render,
  },
}));

vi.mock('./svgSanitize', () => ({
  sanitizeMermaidSvg,
}));

describe('renderMermaidSvg', () => {
  beforeEach(() => {
    initialize.mockReset();
    render.mockReset();
    sanitizeMermaidSvg.mockClear();
  });

  it('initializes mermaid with light or dark theme and sanitizes the rendered SVG', async () => {
    render.mockResolvedValueOnce({ svg: '<svg>light</svg>' });
    const light = await renderMermaidSvg('id-1', 'graph TD; A-->B;', false);
    expect(light).toBe('clean:<svg>light</svg>');
    expect(initialize).toHaveBeenCalledWith(
      expect.objectContaining({
        startOnLoad: false,
        securityLevel: 'strict',
        theme: 'default',
        themeVariables: {},
      })
    );

    render.mockResolvedValueOnce({ svg: '<svg>dark</svg>' });
    const dark = await renderMermaidSvg('id-2', 'graph TD; A-->B;', true);
    expect(dark).toBe('clean:<svg>dark</svg>');
    expect(initialize).toHaveBeenLastCalledWith(
      expect.objectContaining({
        theme: 'base',
        themeVariables: expect.objectContaining({ darkMode: true }),
      })
    );
  });

  it('serializes concurrent render calls and continues after a rejection', async () => {
    const order: string[] = [];
    let releaseFirst!: () => void;
    render
      .mockImplementationOnce(
        () =>
          new Promise((_, reject) => {
            order.push('start-1');
            releaseFirst = () => reject(new Error('boom'));
          })
      )
      .mockImplementationOnce(async () => {
        order.push('start-2');
        return { svg: '<svg>second</svg>' };
      });

    const p1 = renderMermaidSvg('m1', 'bad', false);
    const p2 = renderMermaidSvg('m2', 'good', false);

    // Second render must not start until the first settles
    await vi.waitFor(() => expect(order).toEqual(['start-1']));
    releaseFirst();

    await expect(p1).rejects.toThrow('boom');
    await expect(p2).resolves.toBe('clean:<svg>second</svg>');
    expect(order).toEqual(['start-1', 'start-2']);
  });
});
