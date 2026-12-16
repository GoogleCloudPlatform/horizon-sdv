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

import {
  DEFAULT_BACKEND_PROXY_PATH,
  getBackendUrl,
  getProtocolFullName,
  isBrowserProtocol,
} from "../constants";

(global as any).SVGCircleElement = class SVGCircleElement {
  style = { strokeDashoffset: "" };
};

describe("Constants", () => {
  test("getProtocolFullName fallbacks", () => {
    const originalT = window.t;
    delete (window as any).t;
    expect(getProtocolFullName("UNKNOWN")).toBe("UNKNOWN");
    window.t = originalT;
  });
  test("getBackendUrl keeps local paths and enforces a trailing slash", () => {
    expect(getBackendUrl("/selkies/")).toBe("/selkies/");
    expect(getBackendUrl("/selkies")).toBe("/selkies/");
  });
  test("getBackendUrl falls back for missing, unrendered or off-origin values", () => {
    expect(getBackendUrl()).toBe(DEFAULT_BACKEND_PROXY_PATH);
    expect(getBackendUrl("")).toBe(DEFAULT_BACKEND_PROXY_PATH);
    expect(getBackendUrl("${BACKEND_PROXY_PATH}")).toBe(
      DEFAULT_BACKEND_PROXY_PATH,
    );
    expect(getBackendUrl("//evil.example/")).toBe(DEFAULT_BACKEND_PROXY_PATH);
    expect(getBackendUrl("https://evil.example/")).toBe(
      DEFAULT_BACKEND_PROXY_PATH,
    );
  });
  test("isBrowserProtocol only accepts HTTP", () => {
    expect(isBrowserProtocol("HTTP")).toBe(true);
    expect(isBrowserProtocol("http")).toBe(true);
    expect(isBrowserProtocol("SSH")).toBe(false);
    expect(isBrowserProtocol("RDP")).toBe(false);
  });
  test("getProtocolFullName without window.t and unknown proto", () => {
    const originalT = window.t;
    delete (window as any).t;
    expect(getProtocolFullName("UNKNOWN")).toBe("UNKNOWN");
    expect(getProtocolFullName("HTTP")).toBe("HTTP");
    window.t = originalT;
  });
});
