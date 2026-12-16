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
import { describe, expect, it } from 'vitest';
import { forbiddenMessage, parseForbidden, responseErrorText } from './forbidden';

const BODY = {
  error: 'forbidden',
  requiredRole: 'admin',
  currentRole: 'developer',
  reason:
    'Deleting removes the workflow record and its logs for everyone, including workflows you started.',
};

describe('parseForbidden', () => {
  it('reads the 403 body of Horizon API', () => {
    expect(parseForbidden(JSON.stringify(BODY))).toEqual(BODY);
    expect(parseForbidden(JSON.stringify({ ...BODY, reason: undefined }))?.reason).toBe('');
  });

  it('ignores a body that is not the shared 403 body', () => {
    expect(parseForbidden('')).toBeNull();
    expect(parseForbidden('forbidden')).toBeNull();
    expect(parseForbidden('null')).toBeNull();
    expect(parseForbidden('"forbidden"')).toBeNull();
    expect(parseForbidden(JSON.stringify({ ...BODY, error: 'nope' }))).toBeNull();
    expect(parseForbidden(JSON.stringify({ ...BODY, requiredRole: 3 }))).toBeNull();
    expect(parseForbidden(JSON.stringify({ ...BODY, currentRole: undefined }))).toBeNull();
  });
});

describe('forbiddenMessage', () => {
  it('names both roles and gives the reason', () => {
    expect(forbiddenMessage(BODY)).toBe(
      'Admin role required. You are signed in as Developer. Deleting removes the workflow record and its logs for everyone, including workflows you started.'
    );
    expect(forbiddenMessage({ ...BODY, reason: '' })).toBe(
      'Admin role required. You are signed in as Developer.'
    );
  });
});

describe('responseErrorText', () => {
  it('turns a 403 body into the sentence it carries', async () => {
    const resp = new Response(JSON.stringify(BODY), { status: 403 });
    expect(await responseErrorText(resp, 'delete')).toBe(forbiddenMessage(BODY));
  });

  it('shows other bodies as they are, and a status when the body is empty', async () => {
    expect(await responseErrorText(new Response('boom', { status: 500 }), 'delete')).toBe('boom');
    expect(await responseErrorText(new Response('plain', { status: 403 }), 'delete')).toBe('plain');
    expect(await responseErrorText(new Response('', { status: 409 }), 'abort')).toBe('abort 409');
    expect(
      await responseErrorText(new Response(JSON.stringify(BODY), { status: 500 }), 'submit')
    ).toBe(JSON.stringify(BODY));
  });
});
