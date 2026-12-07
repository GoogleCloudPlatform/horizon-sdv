/*
 #############################################################################
 # Copyright (c) 2024-2026 Accenture, All Rights Reserved.
 #
 # Licensed under the Apache License, Version 2.0 (the "License");
 # you may not use this file except in compliance with the License.
 # You may obtain a copy of the License at
 #
 #         http://www.apache.org/licenses/LICENSE-2.0
 #
 # Unless required by applicable law or agreed to in writing, software
 # distributed under the License is distributed on an "AS IS" BASIS,
 # WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 # See the License for the specific language governing permissions and
 # limitations under the License.
 #
 # -----------------------------------------------------
 # http://www.accenture.com
 # -----------------------------------------------------
 # Description:
 #
 # Removes an MTK Connect agent and testbench based on its registration.
 #
 # 1. It loads environment variables from a .env file using dotenv.
 # 2. It sets up axios with a base URL and authentication credentials
 #    from the environment.
 # 3. removeAgent:
 #    - With MTK_CONNECT_DELETE_OFFLINE_TESTBENCHES, deletes the named testbench
 #      only when that record is a testbench and the portal would show it offline.
 #    - Otherwise deletes the single agent for the current registration.
 #
 #############################################################################
 */

'use strict';

require('dotenv').config();

const fs = require('fs');
const axios = require('axios');
const _ = require("lodash");

/**
 * Sets up the Axios configuration with a base URL and authentication
 * credentials from environment variables.
 */
const { MTK_CONNECT_DOMAIN, MTK_CONNECT_USERNAME, MTK_CONNECT_PASSWORD, MTK_CONNECT_REGISTRATION, MTK_CONNECT_DELETE_OFFLINE_TESTBENCHES, MTK_CONNECT_TESTBENCH } = process.env;

axios.defaults.baseURL = `https://${MTK_CONNECT_DOMAIN}/mtk-connect`;
axios.defaults.auth = {
  username: MTK_CONNECT_USERNAME,
  password: MTK_CONNECT_PASSWORD
};

/** dotenv loads "false" as a string; treat only explicit true/1 as enabled. */
function envFlagTrue(name) {
  const v = process.env[name];
  return v === 'true' || v === '1';
}

/**
 * Resource type, when MTK Connect sends one. The portal's testbench is the agent record,
 * so "agent" and "testbench" are the same kind of resource.
 */
function resourceType(agent) {
  const raw = agent.type ?? agent.kind ?? agent.resourceType ?? agent.resource_type;
  if (raw == null || raw === '') {
    return '';
  }
  if (typeof raw === 'object') {
    return String(raw.name || raw.id || '').toLowerCase();
  }
  return String(raw).toLowerCase();
}

/** True when this record is a testbench, not some other resource that happens to share the name. */
function isTestbench(agent) {
  const type = resourceType(agent);
  if (type) {
    return type === 'testbench' || type === 'agent';
  }
  // Records created for a testbench always carry the agent registration. A name match
  // without one is not a testbench and must not be deleted.
  const registration = agent.registration;
  if (typeof registration === 'string') {
    return registration.length > 0;
  }
  return Boolean(registration && (registration.name || registration.id));
}

/**
 * True when the portal shows the testbench as online.
 * `online` alone is the websocket flag and stays true after a Jenkins agent has stopped,
 * until MTK Connect drops the dead websocket. The portal shows that testbench as offline
 * once `healthy` is false. A missing `healthy` does not count as offline.
 */
function isOnline(agent) {
  if (agent.online !== true || agent.connected === false) {
    return false;
  }
  if (agent.healthy === false) {
    return false;
  }
  const status = typeof agent.status === 'string' ? agent.status.toLowerCase() : '';
  const state = typeof agent.state === 'string' ? agent.state.toLowerCase() : '';
  return status !== 'offline' && status !== 'disconnected' && state !== 'offline' && state !== 'disconnected';
}

/** List every agent. A short first page used to hide the named testbench. */
async function listAllAgents() {
  const all = [];
  const seen = new Set();
  const limit = 100;
  for (let offset = 0; offset < 10000; offset += limit) {
    const response = await axios.get('/api/v1/agents', {params: {limit, offset}});
    if (response.status !== 200) {
      throw new Error(`listing agents failed: HTTP ${response.status}`);
    }
    const page = Array.isArray(response.data && response.data.data) ? response.data.data : [];
    let added = 0;
    for (const agent of page) {
      const id = agent && agent.id != null ? String(agent.id) : '';
      if (id && seen.has(id)) {
        continue;
      }
      if (id) {
        seen.add(id);
      }
      all.push(agent);
      added += 1;
    }
    if (page.length < limit || added === 0) {
      break;
    }
  }
  return all;
}

/** The one-record read has the live online and healthy flags. The list row can be stale. */
async function readAgent(id) {
  const response = await axios.get(`/api/v1/agents/${id}`);
  if (response.status !== 200 || !response.data) {
    throw new Error(`reading agent ${id} failed: HTTP ${response.status}`);
  }
  const body = response.data;
  if (Array.isArray(body.data)) {
    return body.data[0] || body;
  }
  if (body.data && typeof body.data === 'object') {
    return body.data;
  }
  return body;
}

/**
 * Remove MTK Connect agent based on registration and offline testbenches.
 */
async function removeAgent() {

  if (envFlagTrue('MTK_CONNECT_DELETE_OFFLINE_TESTBENCHES')) {
    const name = MTK_CONNECT_TESTBENCH || '';
    if (!name) {
      console.log('No testbench name given, nothing to delete.');
      return;
    }

    const matches = (await listAllAgents()).filter((agent) => agent && agent.name === name);
    if (matches.length === 0) {
      console.log(`No MTK Connect resource named ${name}, nothing to delete.`);
      return;
    }

    for (const listed of matches) {
      let agent = listed;
      try {
        agent = await readAgent(listed.id);
      } catch (err) {
        console.log(`${name}: ${listed.id} detail read failed (${err.message}), using the list entry.`);
      }
      const type = resourceType(agent);
      if (!isTestbench(agent)) {
        console.log(`${name}: ${agent.id} is a ${type || 'non-testbench resource'}, not a testbench, not deleted.`);
        continue;
      }
      if (isOnline(agent)) {
        console.log(`${name}: ${agent.id} is a testbench and is online (online=${agent.online}, healthy=${agent.healthy}), not deleted.`);
        continue;
      }
      console.log(`${name}: ${agent.id} is an offline testbench, delete.`);
      await axios.delete(`/api/v1/agents/${agent.id}`);
      console.log(`${name}: ${agent.id} deleted.`);
    }
  } else {
    const registration = MTK_CONNECT_REGISTRATION || fs.readFileSync('/usr/src/config/registration.name', 'utf-8');
    const agentResponse = await axios.get('/api/v1/agents', {params: {q: JSON.stringify({registration})}});
    if (agentResponse.status === 200 && agentResponse.data.data.length === 1) {
      const { id } = agentResponse.data.data[0];
      console.log(`removing agent with registration ${registration}`);
      await axios.delete(`/api/v1/agents/${id}`);
    }
  }
}


async function main()  {
  try {
    await removeAgent();
  } catch (err) {
    throw err;
  }
}

main()
  .catch((err) => {
    console.error(err.message);
    process.exit(1);
  });
