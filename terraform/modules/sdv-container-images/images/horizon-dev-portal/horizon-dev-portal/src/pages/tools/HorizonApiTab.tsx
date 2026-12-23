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
import { useEffect, useRef, useState } from 'react';
import { Alert, Box, Card, CardContent, CircularProgress, Stack, Typography } from '@mui/material';
import { useTheme } from '@mui/material/styles';
import { apiHorizon } from '../../utils/api';
import { authService } from '../../utils/auth';
import { getAppOriginBase } from '../../utils/publicPath';

type SwaggerRequest = {
  headers?: Record<string, string>;
  [key: string]: unknown;
};

type SwaggerResponse = {
  status?: number;
  [key: string]: unknown;
};

type SwaggerUIBundleFn = (config: {
  domNode: HTMLElement;
  spec: Record<string, unknown>;
  requestInterceptor?: (req: SwaggerRequest) => Promise<SwaggerRequest> | SwaggerRequest;
  responseInterceptor?: (res: SwaggerResponse) => SwaggerResponse;
}) => unknown;

function HorizonApiTab() {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';
  const containerRef = useRef<HTMLDivElement | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    document.documentElement.classList.toggle('dark-mode', isDark);
    return () => {
      document.documentElement.classList.remove('dark-mode');
    };
  }, [isDark]);

  useEffect(() => {
    let cancelled = false;
    const container = containerRef.current;

    async function mountSwagger() {
      setLoading(true);
      setError(null);
      try {
        const [resp, swaggerMod] = await Promise.all([
          apiHorizon('/openapi.json'),
          import('swagger-ui-dist/swagger-ui-bundle'),
          import('swagger-ui-dist/swagger-ui.css'),
        ]);

        if (cancelled) {
          return;
        }

        if (!resp.ok) {
          throw new Error(`Failed to load Horizon API specification (HTTP ${resp.status}).`);
        }

        const rawSpec = (await resp.json()) as Record<string, unknown>;
        if (cancelled || !container) {
          return;
        }

        // Route "Try it out" calls through the same-origin Portal proxy so subpath mounts and
        // local dev work without CORS issues while enforcing the same token and role checks.
        // Strip security and components.securitySchemes from the Portal's in-memory spec copy
        // so Swagger UI hides the Authorize button and per-endpoint lock icons. The button is
        // misleading here because requestInterceptor always overwrites Authorization with the
        // signed-in session token. Server-side Bearer token enforcement in Horizon API and the
        // Portal proxy, as well as the real /openapi.json document, remain untouched.
        const spec: Record<string, unknown> = {
          ...rawSpec,
          servers: [
            {
              url: `${getAppOriginBase()}/api/horizon`,
              description: 'Horizon API via Developer Portal proxy',
            },
          ],
        };
        delete spec.security;
        if (
          spec.components &&
          typeof spec.components === 'object' &&
          !Array.isArray(spec.components)
        ) {
          const components = { ...(spec.components as Record<string, unknown>) };
          delete components.securitySchemes;
          spec.components = components;
        }

        const SwaggerUIBundle = (
          'default' in swaggerMod ? swaggerMod.default : swaggerMod
        ) as SwaggerUIBundleFn;

        container.innerHTML = '';
        SwaggerUIBundle({
          domNode: container,
          spec,
          requestInterceptor: async (req) => {
            await authService.ensureFreshToken();
            const token = authService.getToken();
            if (token) {
              req.headers = {
                ...(req.headers ?? {}),
                Authorization: `Bearer ${token}`,
              };
            }
            return req;
          },
          responseInterceptor: (res) => {
            if (res.status === 401) {
              authService.sessionExpiredRedirectToLogin();
            }
            return res;
          },
        });
        setLoading(false);
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to load Swagger UI.');
          setLoading(false);
        }
      }
    }

    void mountSwagger();

    return () => {
      cancelled = true;
      if (container) {
        container.innerHTML = '';
      }
    };
  }, []);

  return (
    <Card
      variant="outlined"
      sx={{
        display: 'flex',
        flexDirection: 'column',
        minHeight: 'calc(100vh - 235px)',
        overflow: 'hidden',
      }}
    >
      <CardContent
        sx={{
          flex: 1,
          display: 'flex',
          flexDirection: 'column',
          minHeight: 'calc(100vh - 235px)',
          p: 2,
          '&:last-child': { pb: 2 },
        }}
      >
        {error && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {error}
          </Alert>
        )}
        {loading && !error && (
          <Stack direction="row" spacing={1.5} alignItems="center" sx={{ py: 3 }}>
            <CircularProgress size={20} />
            <Typography variant="body2" color="text.secondary">
              Loading Horizon API specification...
            </Typography>
          </Stack>
        )}
        <Box
          ref={containerRef}
          data-testid="horizon-swagger-ui"
          sx={{
            flex: 1,
            width: '100%',
            display: loading || error ? 'none' : 'block',
            '& .swagger-ui .topbar': { display: 'none' },
          }}
        />
      </CardContent>
    </Card>
  );
}

export default HorizonApiTab;
