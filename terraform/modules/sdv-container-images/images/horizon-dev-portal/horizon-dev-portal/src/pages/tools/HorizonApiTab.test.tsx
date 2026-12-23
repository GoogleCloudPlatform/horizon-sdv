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
import { screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { apiHorizon } from '../../utils/api';
import { authService } from '../../utils/auth';
import { renderThemed } from '../../test/render';
import HorizonApiTab from './HorizonApiTab';

const swaggerBundleMock = vi.hoisted(() => vi.fn());

vi.mock('swagger-ui-dist/swagger-ui-bundle', () => ({
  default: swaggerBundleMock,
}));

vi.mock('swagger-ui-dist/swagger-ui.css', () => ({}));

vi.mock('../../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

vi.mock('../../utils/auth', () => ({
  authService: {
    ensureFreshToken: vi.fn(),
    getToken: vi.fn(),
    sessionExpiredRedirectToLogin: vi.fn(),
  },
}));

describe('HorizonApiTab', () => {
  beforeEach(() => {
    swaggerBundleMock.mockReset();
    vi.mocked(apiHorizon).mockReset();
    vi.mocked(authService.ensureFreshToken).mockReset().mockResolvedValue(undefined);
    vi.mocked(authService.getToken).mockReset().mockReturnValue('signed-in-jwt');
    vi.mocked(authService.sessionExpiredRedirectToLogin).mockReset();
  });

  afterEach(() => {
    delete (window as { APP_CONFIG?: unknown }).APP_CONFIG;
    document.documentElement.classList.remove('dark-mode');
  });

  it('loads OpenAPI via apiHorizon, mounts bundled Swagger UI, and injects the signed-in token', async () => {
    (window as { APP_CONFIG?: { publicPath?: string } }).APP_CONFIG = { publicPath: '/dev/' };
    vi.mocked(apiHorizon).mockResolvedValue(
      new Response(
        JSON.stringify({
          openapi: '3.0.3',
          info: { title: 'Horizon API', version: '0.3.5' },
          servers: [{ url: '/horizon-api' }],
          components: {
            securitySchemes: {
              bearerAuth: { type: 'http', scheme: 'bearer', bearerFormat: 'JWT' },
            },
            schemas: { Health: { type: 'object' } },
          },
          security: [{ bearerAuth: [] }],
          paths: {},
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }
      )
    );

    const { container } = renderThemed(<HorizonApiTab />);

    await waitFor(() => {
      expect(swaggerBundleMock).toHaveBeenCalledTimes(1);
    });

    expect(apiHorizon).toHaveBeenCalledWith('/openapi.json');
    expect(container.querySelector('iframe')).toBeNull();

    const cfg = swaggerBundleMock.mock.calls[0][0] as {
      domNode: HTMLElement;
      spec: {
        servers: Array<{ url: string }>;
        security?: unknown;
        components?: { securitySchemes?: unknown; schemas?: unknown };
      };
      requestInterceptor: (req: { headers?: Record<string, string> }) => Promise<{
        headers?: Record<string, string>;
      }>;
      responseInterceptor: (res: { status?: number }) => { status?: number };
    };

    expect(cfg.domNode).toBe(screen.getByTestId('horizon-swagger-ui'));
    expect(cfg.spec.servers).toEqual([
      {
        url: `${window.location.origin}/dev/api/horizon`,
        description: 'Horizon API via Developer Portal proxy',
      },
    ]);
    // Verify the Portal's spec copy strips security/securitySchemes so Swagger UI hides the
    // misleading Authorize button (Portal auto-injects the signed-in session token) while
    // preserving other components like schemas. Server-side Bearer enforcement is untouched.
    expect(cfg.spec.security).toBeUndefined();
    expect(cfg.spec.components?.securitySchemes).toBeUndefined();
    expect(cfg.spec.components?.schemas).toEqual({ Health: { type: 'object' } });

    // Confirm Try-it-out requests still receive the signed-in session Bearer token.
    const intercepted = await cfg.requestInterceptor({ headers: { Accept: 'application/json' } });
    expect(authService.ensureFreshToken).toHaveBeenCalledTimes(1);
    expect(intercepted.headers).toEqual({
      Accept: 'application/json',
      Authorization: 'Bearer signed-in-jwt',
    });

    cfg.responseInterceptor({ status: 401 });
    expect(authService.sessionExpiredRedirectToLogin).toHaveBeenCalledTimes(1);
  });

  it('shows an error alert when fetching /openapi.json fails', async () => {
    vi.mocked(apiHorizon).mockResolvedValue(new Response('unauthorized', { status: 401 }));

    renderThemed(<HorizonApiTab />);

    expect(
      await screen.findByText('Failed to load Horizon API specification (HTTP 401).')
    ).toBeInTheDocument();
    expect(swaggerBundleMock).not.toHaveBeenCalled();
  });

  it('syncs html.dark-mode with MUI theme mode and cleans up on unmount', async () => {
    vi.mocked(apiHorizon).mockResolvedValue(
      new Response(JSON.stringify({ openapi: '3.0.3', paths: {} }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    );

    const { unmount } = renderThemed(<HorizonApiTab />, { mode: 'dark' });
    expect(document.documentElement.classList.contains('dark-mode')).toBe(true);

    unmount();
    expect(document.documentElement.classList.contains('dark-mode')).toBe(false);

    renderThemed(<HorizonApiTab />, { mode: 'light' });
    expect(document.documentElement.classList.contains('dark-mode')).toBe(false);
  });
});
