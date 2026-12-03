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
import { render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { apiHorizon } from '../utils/api';
import { AccessProvider, usePortalAccess } from './AccessProvider';
import { meBody } from '../test/portalAccessFixture';
import { CAP, hasGrant } from '../utils/portalAccess';

vi.mock('../utils/api', () => ({
  apiHorizon: vi.fn(),
}));

const apiHorizonMock = vi.mocked(apiHorizon);

function Probe() {
  const access = usePortalAccess();
  return (
    <>
      <div>{access ? access.role : 'none'}</div>
      {access && (
        <div>
          {access.name}: view {hasGrant(access, CAP.view) ? 'yes' : 'no'}, submit{' '}
          {hasGrant(access, CAP.submit) ? 'yes' : 'no'}
        </div>
      )}
    </>
  );
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('AccessProvider', () => {
  beforeEach(() => {
    apiHorizonMock.mockReset();
  });

  it('reads the caller from GET /v1/me', async () => {
    apiHorizonMock.mockResolvedValue(json(meBody('admin')));
    render(
      <AccessProvider>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('admin')).toBeInTheDocument();
    expect(apiHorizonMock).toHaveBeenCalledTimes(1);
    expect(apiHorizonMock).toHaveBeenCalledWith('/v1/me');
  });

  it('passes the decisions of Horizon API on to the UI', async () => {
    apiHorizonMock.mockResolvedValue(json(meBody('viewer', { name: 'qa-viewer' })));
    render(
      <AccessProvider>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('viewer')).toBeInTheDocument();
    expect(await screen.findByText('qa-viewer: view yes, submit no')).toBeInTheDocument();
  });

  it('stays closed when the API denies the caller or returns a non-contract body', async () => {
    apiHorizonMock.mockResolvedValueOnce(new Response(null, { status: 403 }));
    const denied = render(
      <AccessProvider retryDelaysMs={[]}>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalledTimes(1));
    expect(screen.getByText('none')).toBeInTheDocument();
    denied.unmount();

    apiHorizonMock.mockResolvedValueOnce(json({ role: 'nope' }));
    render(
      <AccessProvider retryDelaysMs={[]}>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalledTimes(2));
    expect(screen.getByText('none')).toBeInTheDocument();
  });

  it('asks again when the user returns to the window while access is unknown', async () => {
    apiHorizonMock
      .mockResolvedValueOnce(new Response(null, { status: 403 }))
      .mockResolvedValueOnce(json(meBody('developer', { name: 'qa-developer' })));
    render(
      <AccessProvider retryDelaysMs={[]}>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalledTimes(1));
    expect(screen.getByText('none')).toBeInTheDocument();

    window.dispatchEvent(new Event('focus'));

    expect(await screen.findByText('developer')).toBeInTheDocument();
    expect(apiHorizonMock).toHaveBeenCalledTimes(2);
  });

  it('does not ask again on focus once access is known', async () => {
    apiHorizonMock.mockResolvedValue(json(meBody('admin')));
    render(
      <AccessProvider retryDelaysMs={[]}>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('admin')).toBeInTheDocument();
    window.dispatchEvent(new Event('focus'));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(apiHorizonMock).toHaveBeenCalledTimes(1);
  });

  it('retries a transient 503 and shows access once the API recovers', async () => {
    apiHorizonMock
      .mockResolvedValueOnce(new Response('restarting', { status: 503 }))
      .mockResolvedValueOnce(json(meBody('developer', { name: 'qa-developer' })));
    render(
      <AccessProvider retryDelaysMs={[0]}>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('developer')).toBeInTheDocument();
    expect(await screen.findByText('qa-developer: view yes, submit yes')).toBeInTheDocument();
    expect(apiHorizonMock).toHaveBeenCalledTimes(2);
  });

  it('retries a 200 whose body does not match the contract and shows access once it does', async () => {
    apiHorizonMock
      .mockResolvedValueOnce(json({ role: 'nope' }))
      .mockResolvedValueOnce(json(meBody('developer', { name: 'qa-developer' })));
    render(
      <AccessProvider retryDelaysMs={[0]}>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('developer')).toBeInTheDocument();
    expect(apiHorizonMock).toHaveBeenCalledTimes(2);
  });

  it('retries a request that throws and gives up after the last retry', async () => {
    apiHorizonMock
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce(json(meBody('viewer')));
    render(
      <AccessProvider retryDelaysMs={[0]}>
        <Probe />
      </AccessProvider>
    );
    expect(await screen.findByText('viewer')).toBeInTheDocument();
    expect(apiHorizonMock).toHaveBeenCalledTimes(2);
  });

  it('stops after the configured retries when the API keeps failing', async () => {
    apiHorizonMock.mockResolvedValue(new Response('down', { status: 502 }));
    render(
      <AccessProvider retryDelaysMs={[0, 0]}>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalledTimes(3));
    expect(screen.getByText('none')).toBeInTheDocument();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(apiHorizonMock).toHaveBeenCalledTimes(3);
  });

  it('does not retry a 4xx other than 429', async () => {
    apiHorizonMock.mockResolvedValue(new Response(null, { status: 404 }));
    render(
      <AccessProvider retryDelaysMs={[0, 0]}>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalledTimes(1));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(apiHorizonMock).toHaveBeenCalledTimes(1);
    expect(screen.getByText('none')).toBeInTheDocument();
  });

  it('leaves access unknown on 401 so the API client can refresh or redirect', async () => {
    apiHorizonMock.mockResolvedValue(new Response(null, { status: 401 }));
    render(
      <AccessProvider>
        <Probe />
      </AccessProvider>
    );
    await waitFor(() => expect(apiHorizonMock).toHaveBeenCalled());
    expect(screen.getByText('none')).toBeInTheDocument();
  });
});
