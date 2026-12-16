/**
 * Copyright 2026 Google LLC
 * Modifications Copyright (c) 2026 Accenture, All Rights Reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

export const CONFIG_KEY = "cws_preflight_config";
export const DEFAULT_RETRY_INTERVAL_MS = 1000;
export const MAX_BACKOFF_INTERVAL_MS = 30000;
export const PROGRESS_RING_CIRCUMFERENCE = 282.7;

export const APP_STATUS_HEADER = "x-app-status";
export const APP_STATUS_STARTING = "STARTING";

export const DEFAULT_BACKEND_PROXY_PATH = "/selkies/";

/**
 * Protocols the browser can open. Others (SSH) need an external client and are
 * listed for information only.
 */
export const BROWSER_PROTOCOLS: ReadonlyArray<string> = ["HTTP"];

/**
 * Whether a protocol has a browser client.
 * @param protocol The protocol name (e.g., 'HTTP', 'SSH').
 */
export function isBrowserProtocol(protocol: string): boolean {
  return BROWSER_PROTOCOLS.includes(protocol.toUpperCase());
}

/**
 * Resolves the same-origin path of the Selkies desktop backend.
 * Falls back to the default when the server value is missing, unrendered or
 * not a local path, so a bad config can never redirect off-origin.
 * @param backendPath The BACKEND_PROXY_PATH rendered by the server.
 */
export function getBackendUrl(backendPath?: string): string {
  if (
    !backendPath ||
    !backendPath.startsWith("/") ||
    backendPath.startsWith("//")
  ) {
    return DEFAULT_BACKEND_PROXY_PATH;
  }
  return backendPath.endsWith("/") ? backendPath : `${backendPath}/`;
}

/**
 * Helper to get the full localized name of a connection protocol.
 */
export function getProtocolFullName(proto: string): string {
  const labels: Record<string, string> = {
    http: "label_protocol_http",
    ssh: "label_protocol_ssh",
  };
  const key = labels[proto.toLowerCase()];
  return key && window.t
    ? window.t(key, proto.toUpperCase())
    : proto.toUpperCase();
}
