// Copyright 2025 The go-taas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Feature-52 (HAMI-based vGPU slicing pool) e2e suite, run against the
// compose stack gateway. Covers the acceptance criteria of
// docs/design/vgpu-slicing-pool.md reachable from the outside: the admin
// pool table (AC1), the create-dialog validation (AC2), the pool detail
// node/per-GPU allocation (AC3/AC4), the deploy-form shared-GPU mode
// (AC5), the invalid/ungranted slice (AC7), the delete-blocked guard
// (AC9), the negative realm separation (AC11), the role gate (AC12), and
// the states (AC13).
//
// The compose stack has no real HAMI, so pool membership and per-GPU
// capacity are populated by the Controller from the host cluster's node
// labels. The suite exercises the pool CRUD, validation, tenant-visible
// grant-filtered list, deploy-time slice validation, and the realm/role
// negatives against the real gateway; the browser cases drive the admin
// pages and the deploy form's shared-GPU mode.

const api = require('../page-objects/api.js');
const rowActions = require('../page-objects/rowActions.js');

const { execSync } = require('child_process');

// seedVgpuInventory publishes an accelerator.inventory snapshot that carries
// one HAMi-sliced node (gpu=on, 2 of 20 slices allocated) so pool membership
// and utilization can be exercised against the compose stack, which has no
// Controller. It reuses the accelerator seed program with -vgpu.
function seedVgpuInventory(browser) {
  const path = require('path');
  const repoRoot = path.resolve(__dirname, '..', '..', '..');
  const cmd = [
    'docker run --rm --network go-taas_default',
    '-e GOPROXY=https://goproxy.cn,direct',
    '-v go-taas-go-mod-cache:/go/pkg/mod',
    '-v go-taas-go-build-cache:/root/.cache/go-build',
    `-v "${repoRoot}":/app`,
    '-w /app/test/e2e/seed/accelerator',
    'golang:1.26-alpine',
    'sh -c "go run seed_accelerator.go -vgpu"',
  ].join(' ');
  try {
    execSync(cmd, { stdio: 'pipe', timeout: 120000 });
  } catch (e) {
    browser.assert.fail(`seedVgpuInventory failed: ${e.message}`);
  }
}

module.exports = {
  '@tags': ['vgpu-slicing-pool', 'feature-52'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-vgpu-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    api.seedSession(browser, 'admin', browser.globals.orgA);
    api.seedSession(browser, 'user', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  // ---- Surface separation (AC11/AC12) ----

  'AC11: vGPU pool admin APIs are admin-only (user realm rejected 10038)': function (browser) {
    const org = browser.globals.orgA;
    // Admin realm can list.
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/vgpu-pools?limit=50',
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertOk(browser, res, 'AC11: admin list reachable');
    });
    // A user-realm session token on an admin route -> 10038.
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/vgpu-pools?limit=50',
      org,
      sessionRealm: 'user'
    }, (res) => {
      api.assertBusinessError(browser, res, 10038, 'AC11: user realm rejected on admin list');
    });
    // A user-realm session cannot create a pool either.
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'user',
      body: {name: 'pool-x', labelKey: 'k', labelValue: 'v'}
    }, (res) => {
      api.assertBusinessError(browser, res, 10038, 'AC11: user realm rejected on admin create');
    });
  },

  'AC12: vGPU pool admin RPCs require the admin role (10036)': function (browser) {
    const org = browser.globals.orgA;
    const nonMemberUser = `33333333-4444-4444-4444-${browser.globals.runId.toString().padStart(12, '0').slice(-12)}`;
    api.seedSession(browser, 'admin', org, 'admin', nonMemberUser, {noMember: true});
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/vgpu-pools?limit=50',
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 10036, 'AC12: non-member session denied');
    });
  },

  'AC11: the admin page is served at /admin/vgpu-pools and the user deploy form uses /api/v1/vgpu-pools': function (browser) {
    const org = browser.globals.orgA;
    // Create a pool so the admin table renders (the table only appears
    // when at least one pool exists; otherwise the empty state shows).
    const name = `pool-page-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      api.assertOk(browser, res, 'AC11: create pool for page');
      browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
      browser.url(browser.globals.baseUrl + '/admin/vgpu-pools');
      browser.waitForElementPresent('[data-testid="vgpu-pool-table"]', 15000, 'AC11: admin page served');
      browser.waitForElementPresent('[data-testid="nav-vgpu-pools"]', 15000, 'AC11: admin nav entry');
      // The tenant-visible list is a user-surface RPC.
      api.request(browser, {
        method: 'GET',
        path: '/api/v1/vgpu-pools?limit=50',
        org,
        sessionRealm: 'user'
      }, (res2) => {
        api.assertOk(browser, res2, 'AC11: tenant-visible list reachable on user realm');
      });
    });
  },

  // ---- API contract (AC1/AC2/AC9/AC10) ----

  'AC1/AC2/AC10: create a pool, list it, read it back, validate errors, and delete it': function (browser) {
    const org = browser.globals.orgA;
    const name = `pool-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [
          {name: 'small', memoryGib: 8, computePct: 25},
          {name: 'medium', memoryGib: 16, computePct: 50}
        ]
      }
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC1: create pool');
      const poolId = body.pool.poolId;
      browser.assert.ok(Boolean(poolId), 'AC1: poolId returned');
      browser.assert.equal(body.pool.name, name, 'AC1: name echoed');
      browser.assert.equal(body.pool.placementPolicy, 'binpack', 'AC1: policy echoed');
      browser.assert.equal(body.pool.templates.length, 2, 'AC1: templates echoed');

      // List.
      api.request(browser, {
        method: 'GET',
        path: '/api/v1/admin/vgpu-pools?limit=50',
        org,
        sessionRealm: 'admin'
      }, (res2) => {
        const body2 = api.assertOk(browser, res2, 'AC1: list pools');
        const found = (body2.pools || []).find((p) => p.poolId === poolId);
        browser.assert.ok(Boolean(found), 'AC1: created pool in list');
        browser.assert.equal(found.name, name, 'AC1: list name');

        // Get.
        api.request(browser, {
          method: 'GET',
          path: `/api/v1/admin/vgpu-pools/${poolId}`,
          org,
          sessionRealm: 'admin'
        }, (res3) => {
          const body3 = api.assertOk(browser, res3, 'AC1: get pool');
          browser.assert.equal(body3.pool.name, name, 'AC1: get name');
          browser.assert.ok(Array.isArray(body3.nodes), 'AC1: nodes array present');
          browser.assert.ok(Array.isArray(body3.services), 'AC1: services array present');

          // Invalid name -> 13401.
          api.request(browser, {
            method: 'POST',
            path: '/api/v1/admin/vgpu-pools',
            org,
            sessionRealm: 'admin',
            body: {name: 'Bad Name!', labelKey: 'k', labelValue: 'v'}
          }, (res4) => {
            api.assertBusinessError(browser, res4, 13401, 'AC2: invalid name -> 13401');

            // Invalid template -> 13402.
            api.request(browser, {
              method: 'POST',
              path: '/api/v1/admin/vgpu-pools',
              org,
              sessionRealm: 'admin',
              body: {
                name: 'pool-b', labelKey: 'k', labelValue: 'v',
                templates: [{name: 'small', memoryGib: 0, computePct: 25}]
              }
            }, (res5) => {
              api.assertBusinessError(browser, res5, 13402, 'AC2: invalid template -> 13402');

              // Unknown pool -> 13406.
              api.request(browser, {
                method: 'GET',
                path: '/api/v1/admin/vgpu-pools/00000000-0000-0000-0000-000000000000',
                org,
                sessionRealm: 'admin'
              }, (res6) => {
                api.assertBusinessError(browser, res6, 13406, 'AC2: unknown pool -> 13406');

                // Delete the idle pool.
                api.request(browser, {
                  method: 'DELETE',
                  path: `/api/v1/admin/vgpu-pools/${poolId}`,
                  org,
                  sessionRealm: 'admin'
                }, (res7) => {
                  api.assertOk(browser, res7, 'AC9: delete idle pool');
                });
              });
            });
          });
        });
      });
    });
  },

  'AC2: a malformed (non-UUID) pool id returns 13406, not an internal error': function (browser) {
    const org = browser.globals.orgA;
    // A malformed pool id is an unknown pool and must map to 13406.
    // (Regression: postgres rejects the non-UUID literal and surfaced as
    // code 13 internal error instead of 13406.)
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/vgpu-pools/not-a-uuid',
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 13406, 'AC2: malformed pool id -> 13406');
    });
  },

  'AC9: deleting a pool with active slice users returns 13405': function (browser) {
    const org = browser.globals.orgA;
    const name = `pool-inuse-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC9: create pool');
      const poolId = body.pool.poolId;

      // Register a model + image so a shared-GPU service can be created.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
      }, (res2) => {
        const model = api.assertOk(browser, res2, 'AC9: register model');
        api.request(browser, {
          method: 'POST',
          path: '/api/v1/admin/inference-services',
          org,
          sessionRealm: 'admin',
          body: {
            name: `${name}-svc`,
            modelId: model.modelId,
            modelVersion: 'v1',
            imageId: 'img-vllm-nvidia-v063',
            replicas: '1',
            accelerator: 'nvidia',
            acceleratorType: 'gpu',
            poolId,
            sliceTemplateId: 'small'
          }
        }, (res3) => {
          const created = api.assertOk(browser, res3, 'AC9: create shared-GPU service');
          browser.assert.ok(Boolean(created.serviceId), 'AC9: serviceId returned');

          // Deleting the pool now is blocked -> 13405.
          api.request(browser, {
            method: 'DELETE',
            path: `/api/v1/admin/vgpu-pools/${poolId}`,
            org,
            sessionRealm: 'admin'
          }, (res4) => {
            api.assertBusinessError(browser, res4, 13405, 'AC9: delete blocked -> 13405');
          });
        });
      });
    });
  },

  'AC7: a deploy referencing an invalid/ungranted pool returns 13403': function (browser) {
    const org = browser.globals.orgA;
    const name = `pool-13403-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC7: create pool');
      const poolId = body.pool.poolId;

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
      }, (res2) => {
        const model = api.assertOk(browser, res2, 'AC7: register model');
        const base = {
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: 'img-vllm-nvidia-v063',
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        };
        // Unknown pool -> 13403.
        api.request(browser, {
          method: 'POST',
          path: '/api/v1/admin/inference-services',
          org,
          sessionRealm: 'admin',
          body: Object.assign({}, base, {name: `${name}-unknown-pool`, poolId: '00000000-0000-0000-0000-000000000000', sliceTemplateId: 'small'})
        }, (res3) => {
          api.assertBusinessError(browser, res3, 13403, 'AC7: unknown pool -> 13403');
        });
        // Unknown template in a valid pool -> 13403.
        api.request(browser, {
          method: 'POST',
          path: '/api/v1/admin/inference-services',
          org,
          sessionRealm: 'admin',
          body: Object.assign({}, base, {name: `${name}-unknown-tpl`, poolId, sliceTemplateId: 'nope'})
        }, (res4) => {
          api.assertBusinessError(browser, res4, 13403, 'AC7: unknown template -> 13403');
        });
        // Malformed (non-UUID) poolId at deploy time -> 13403, not an
        // internal error. (Regression VGPU-1: the pool id reached the
        // postgres query unvalidated and surfaced as code 13.)
        api.request(browser, {
          method: 'POST',
          path: '/api/v1/admin/inference-services',
          org,
          sessionRealm: 'admin',
          body: Object.assign({}, base, {name: `${name}-malformed-pool`, poolId: 'missing', sliceTemplateId: 'small'})
        }, (res5) => {
          api.assertBusinessError(browser, res5, 13403, 'AC7: malformed poolId at deploy -> 13403');
        });
      });
    });
  },

  'AC7: the tenant-visible pool list is grant-filtered and carries templates': function (browser) {
    const org = browser.globals.orgA;
    const name = `pool-tenant-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC7: create pool');
      const poolId = body.pool.poolId;
      // The user surface lists the pool (default-allow grant) with templates.
      api.request(browser, {
        method: 'GET',
        path: '/api/v1/vgpu-pools?limit=50',
        org,
        sessionRealm: 'user'
      }, (res2) => {
        const body2 = api.assertOk(browser, res2, 'AC7: tenant list');
        const found = (body2.pools || []).find((p) => p.poolId === poolId);
        browser.assert.ok(Boolean(found), 'AC7: pool in tenant list');
        browser.assert.equal(found.name, name, 'AC7: tenant list name');
        browser.assert.ok(Array.isArray(found.templates) && found.templates.length === 1, 'AC7: templates carried');
      });
    });
  },

  // ---- UI flow (AC1/AC13) ----

  'AC1/AC13: the admin page renders the pool table and the create dialog': function (browser) {
    const org = browser.globals.orgA;
    // Create a pool so the table renders.
    const name = `pool-table-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      api.assertOk(browser, res, 'AC1: create pool for table');
      browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
      browser.url(browser.globals.baseUrl + '/admin/vgpu-pools');
      browser.waitForElementPresent('[data-testid="vgpu-pool-table"]', 15000, 'AC1: table renders');
      browser.waitForElementPresent('[data-testid="vgpu-pool-search"]', 10000, 'AC1: search');
      browser.waitForElementPresent('[data-testid="vgpu-pool-filter-policy"]', 10000, 'AC1: policy filter');
      browser.waitForElementPresent('[data-testid="vgpu-pool-create"]', 10000, 'AC1: create button');
      // AC7: the three placement policies are explained above the table.
      browser.waitForElementPresent('[data-testid="vgpu-policy-guide"]', 10000, 'AC7: policy guide');
      browser.waitForElementPresent('[data-testid="vgpu-policy-guide-binpack"]', 10000, 'AC7: binpack card');
      browser.waitForElementPresent('[data-testid="vgpu-policy-guide-spread"]', 10000, 'AC7: spread card');
      browser.waitForElementPresent('[data-testid="vgpu-policy-guide-mutex"]', 10000, 'AC7: mutex card');
      browser.waitForElementPresent('[data-testid="vgpu-policy-note"]', 10000, 'AC7: policy note');
      // Open the create dialog and verify the fields.
      browser.click('[data-testid="vgpu-pool-create"]');
      browser.waitForElementPresent('[data-testid="vgpu-pool-create-dialog"]', 10000, 'AC2: create dialog');
      browser.waitForElementPresent('[data-testid="vgpu-pool-name-input"]', 10000, 'AC2: name input');
      browser.waitForElementPresent('[data-testid="vgpu-pool-label-key-input"]', 10000, 'AC2: label key input');
      browser.waitForElementPresent('[data-testid="vgpu-pool-label-value-input"]', 10000, 'AC2: label value input');
      browser.waitForElementPresent('[data-testid="vgpu-pool-policy-select"]', 10000, 'AC2: policy select');
      browser.waitForElementPresent('[data-testid="vgpu-pool-policy-hint"]', 10000, 'AC7: policy explanation in the dialog');
      // AC8: the selector accepts any node label and says so.
      browser.waitForElementPresent('[data-testid="vgpu-pool-label-value-hint"]', 10000, 'AC8: any-node-label hint');
      browser.waitForElementPresent('[data-testid="vgpu-pool-save"]', 10000, 'AC2: save button');
    });
  },

  'AC13: the admin page renders the permission-denied state for a non-admin session': function (browser) {
    const org = browser.globals.orgA;
    const nonMemberUser = `33333333-4444-4444-4444-${browser.globals.runId.toString().padStart(12, '0').slice(-12)}`;
    api.seedSession(browser, 'admin', org, 'admin', nonMemberUser, {noMember: true});
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/vgpu-pools');
    browser.waitForElementPresent('[data-testid="vgpu-pool-permission-denied"]', 15000, 'AC13: permission-denied state');
  },

  'AC13: the admin page renders the empty state when no pools match': function (browser) {
    const org = browser.globals.orgA;
    // The admin pool list is platform-wide, so it is not empty after
    // other tests create pools. Search for a name that matches nothing
    // so the filtered list is empty and the empty state renders.
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/vgpu-pools');
    browser.waitForElementPresent('[data-testid="vgpu-pool-search"]', 15000, 'AC13: search renders');
    browser.setValue('[data-testid="vgpu-pool-search"]', 'no-such-pool-xyz');
    browser.waitForElementPresent('[data-testid="vgpu-pool-empty"]', 15000, 'AC13: empty state');
  },

  'AC15: the pool shows member slice utilization; detail actions are one compact group': function (browser) {
    const org = browser.globals.orgA;
    seedVgpuInventory(browser);
    const name = `pool-util-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'gpu',
        labelValue: 'on',
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}],
      },
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC15: create pool');
      // The seeded node reports 2 of 20 slices used: the pool is 10% busy in
      // both units (2/20 slices) even though the other seeded node is fully
      // used, because it is not a member.
      browser.assert.equal(body.pool.utilizationPct, '10', 'AC15: create reports slice utilization');
      browser.assert.equal(body.pool.nodeCount, '1', 'AC15: one member node');
      const poolId = body.pool.poolId;

      api.request(browser, {
        method: 'GET',
        path: `/api/v1/admin/vgpu-pools/${poolId}`,
        org,
        sessionRealm: 'admin',
      }, (res2) => {
        const detail = api.assertOk(browser, res2, 'AC15: pool detail');
        browser.assert.equal(detail.pool.utilizationPct, '10', 'AC15: detail reports the same utilization');

        browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
        browser.url(browser.globals.baseUrl + `/admin/vgpu-pools/${poolId}`);
        browser.waitForElementPresent('[data-testid="vgpu-pool-detail-name"]', 15000, 'AC15: detail page');
        browser.waitForElementPresent('[data-testid="vgpu-pool-utilization-bar"]', 10000, 'AC15: utilization bar');
        browser.assert.containsText(
          '[data-testid="vgpu-pool-utilization-bar"]',
          '10%',
          'AC15: bar shows the member slice ratio',
        );
        // Edit and delete share one right-aligned toolbar instead of being
        // spread across the header row.
        browser.assert.elementPresent(
          '[data-testid="vgpu-pool-detail-actions"] [data-testid="vgpu-pool-edit-' + poolId + '"]',
          'AC15: edit action inside the header action group',
        );
        browser.assert.elementPresent(
          '[data-testid="vgpu-pool-detail-actions"] [data-testid="vgpu-pool-delete-' + poolId + '"]',
          'AC15: delete action inside the header action group',
        );
      });
    });
  },

  'AC5: the deploy form toggles Shared GPU and reveals the pool/template dropdowns': function (browser) {
    const org = browser.globals.orgA;
    // Create a pool so the deploy form has a usable pool.
    const name = `pool-deploy-${browser.globals.runId}`;
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name,
        labelKey: 'go-taas.com/vgpu-pool',
        labelValue: name,
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}]
      }
    }, (res) => {
      api.assertOk(browser, res, 'AC5: create pool');
      // Register a model so the deploy dialog can be opened.
      const modelName = `model-deploy-${browser.globals.runId}`;
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name: modelName, version: 'v1', weightPath: `models/${modelName}/`}
      }, (res2) => {
        api.assertOk(browser, res2, 'AC5: register model');
        // Navigate to the models page and open the deploy dialog.
        browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
        browser.url(browser.globals.baseUrl + '/admin/models');
        rowActions.click(browser, `model-actions-${modelName}`, `deploy-${modelName}`, 'AC5: deploy button');
        // The deploy button opens the inference-services page with the
        // inline create panel expanded and the model preselected.
        browser.waitForElementPresent('[data-testid="deploy-panel"]', 15000, 'AC5: deploy panel opens');
        browser.waitForElementPresent('[data-testid="deploy-model-select"]', 10000, 'AC5: model select present');
        browser.waitForElementPresent('[data-testid="deploy-shared-gpu-toggle"]', 15000, 'AC5: shared-GPU toggle present');
        // The toggle is enabled because a usable pool exists.
        browser.getAttribute('[data-testid="deploy-shared-gpu-toggle"]', 'disabled', (res3) => {
          browser.assert.equal(res3.value, null, 'AC5: toggle enabled when a pool exists');
        });
        // Toggle it on and verify the dropdowns appear.
        browser.click('[data-testid="deploy-shared-gpu-toggle"]');
        browser.waitForElementPresent('[data-testid="deploy-pool-select"]', 10000, 'AC5: pool dropdown');
        browser.waitForElementPresent('[data-testid="deploy-slice-template-select"]', 10000, 'AC5: slice template dropdown');
        browser.waitForElementPresent('[data-testid="deploy-shared-gpu-note"]', 10000, 'AC5: shared-GPU note');
        browser.waitForElementPresent(
          '[data-testid="deploy-shared-gpu-constraints"]',
          10000,
          'AC5: fixed-shape explanation',
        );
        // A slice is one device in one pod: the shape controls lock down.
        const locked = [
          ['deploy-replicas-input', 'replicas'],
          ['deploy-topology-select', 'topology'],
          ['deploy-gpu-per-pod', 'cards per pod'],
          ['deploy-priority-select', 'priority'],
          ['deploy-rdma-toggle', 'RDMA'],
          ['deploy-as-enabled', 'autoscaling'],
        ];
        locked.forEach(([testId, label]) => {
          browser.getAttribute(`[data-testid="${testId}"]`, 'disabled', (res2) => {
            browser.assert.ok(res2.value !== null, `AC5: ${label} locked with shared GPU`);
          });
        });
      });
    });
  },

  'AC16: a vGPU service shows the mode and disables scale/autoscaling on list and detail': function (browser) {
    const org = browser.globals.orgA;
    seedVgpuInventory(browser);
    const tag = `${browser.globals.runId}-${browser.globals.testSeq}`;
    const poolName = `pool-mode-${tag}`;
    const serviceName = `svc-vgpu-${tag}`;
    const modelName = `model-vgpu-${tag}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/vgpu-pools',
      org,
      sessionRealm: 'admin',
      body: {
        name: poolName,
        labelKey: 'gpu',
        labelValue: 'on',
        placementPolicy: 'binpack',
        templates: [{name: 'small', memoryGib: 8, computePct: 25}],
      },
    }, (res) => {
      const pool = api.assertOk(browser, res, 'AC16: create pool').pool;
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        sessionRealm: 'admin',
        body: {name: modelName, version: 'v1', weightPath: `models/${modelName}/`},
      }, (res2) => {
        const model = api.assertOk(browser, res2, 'AC16: register model');
        api.request(browser, {
          method: 'POST',
          path: '/api/v1/admin/inference-services',
          org,
          sessionRealm: 'admin',
          body: {
            name: serviceName,
            modelId: model.modelId,
            modelVersion: 'v1',
            imageId: 'img-vllm-nvidia-v063',
            replicas: 1,
            accelerator: 'nvidia',
            poolId: pool.poolId,
            sliceTemplateId: 'small',
            autoscaling: {enabled: false, minReplicas: 1, maxReplicas: 4, targetConcurrency: 10},
          },
        }, (res3) => {
          const created = api.assertOk(browser, res3, 'AC16: create shared service');

          // List: the mode column names the vGPU slice and the whole-card
          // actions are disabled with a reason.
          browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
          browser.url(browser.globals.baseUrl + '/admin/inference-services');
          browser.waitForElementPresent('[data-testid="service-row-' + serviceName + '"]', 15000, 'AC16: service row');
          // The table header and the row must line up column by column, and no
          // header may wrap onto a second line (a column count mismatch once
          // shifted every cell after the mode badge by one column).
          browser.execute(function () {
            const table = document.querySelector('[data-testid="services-table"]');
            const heads = [...table.querySelectorAll('thead th')];
            const cells = [...table.querySelectorAll('tbody tr:first-child td')];
            const misaligned = heads
              .map((h, i) => Math.abs(h.getBoundingClientRect().left - cells[i].getBoundingClientRect().left))
              .filter((d) => d > 1.5);
            const wrapped = heads.filter((h) => h.getBoundingClientRect().height > 34);
            return {
              headCount: heads.length,
              cellCount: cells.length,
              misaligned: misaligned.length,
              wrapped: wrapped.length,
            };
          }, [], (res) => {
            const v = res.value || {};
            browser.assert.equal(v.headCount, v.cellCount, 'AC16: header and row column counts match');
            browser.assert.equal(v.misaligned, 0, 'AC16: every column is aligned');
            browser.assert.equal(v.wrapped, 0, 'AC16: headers stay on one line');
          });
          browser.assert.containsText(
            '[data-testid="service-mode-' + serviceName + '"]',
            'vGPU',
            'AC16: list shows the vGPU mode',
          );
          browser.click('[data-testid="service-actions-' + serviceName + '"]');
          browser.waitForElementPresent('[data-testid="scale-' + serviceName + '"]', 10000, 'AC16: scale entry');
          // The menu lives in a portal, so the table's scroll container can
          // neither clip it nor grow a scrollbar for it.
          browser.execute(function (name) {
            const menu = document.querySelector(`[data-testid="service-actions-${name}-menu"]`);
            const rect = menu.getBoundingClientRect();
            const table = document.querySelector('[data-testid="services-table"]');
            return {
              portaled: menu.parentElement === document.body,
              insideViewport:
                rect.top >= 0 &&
                rect.left >= 0 &&
                rect.bottom <= window.innerHeight &&
                rect.right <= window.innerWidth,
              insideTable: table ? table.contains(menu) : false,
            };
          }, [serviceName], (res) => {
            const v = res.value || {};
            browser.assert.equal(v.portaled, true, 'AC16: actions menu is portaled to body');
            browser.assert.equal(v.insideViewport, true, 'AC16: actions menu stays inside the viewport');
            browser.assert.equal(v.insideTable, false, 'AC16: actions menu is not clipped by the table');
          });
          browser.getAttribute('[data-testid="scale-' + serviceName + '"]', 'disabled', (res4) => {
            browser.assert.ok(res4.value !== null, 'AC16: scale disabled for a vGPU service');
          });
          browser.getAttribute('[data-testid="autoscaling-' + serviceName + '"]', 'disabled', (res5) => {
            browser.assert.ok(res5.value !== null, 'AC16: autoscaling disabled for a vGPU service');
          });

          // Detail: the pool is named, not its id, and the same actions are
          // disabled in the lifecycle menu.
          browser.url(browser.globals.baseUrl + `/admin/inference-services/${created.serviceId}`);
          browser.waitForElementPresent('[data-testid="service-detail-name"]', 15000, 'AC16: detail page');
          browser.assert.containsText(
            '[data-testid="service-detail-mode"]',
            'vGPU',
            'AC16: detail shows the vGPU mode',
          );
          browser.assert.containsText(
            '[data-testid="service-detail-pool"]',
            poolName,
            'AC16: detail names the pool instead of its id',
          );
          browser.assert.elementPresent(
            '[data-testid="service-detail-actions"] [data-testid="service-detail-more"]',
            'AC16: lifecycle actions in the header group',
          );
          // Adjusting the spec on a vGPU service locks the fixed slice shape:
          // single node, one replica, one card per pod, no priority, no RDMA,
          // and the parallelism is derived rather than edited.
          browser.click('[data-testid="service-topology-edit"]');
          browser.waitForElementPresent('[data-testid="topology-dialog"]', 10000, 'AC16: topology dialog');
          browser.assert.elementPresent(
            '[data-testid="topology-shared-gpu-constraints"]',
            'AC16: fixed-shape notice in the dialog',
          );
          browser.assert.not.elementPresent(
            '[data-testid="topology-tp-input"]',
            'AC16: tensor parallelism is not edited in the dialog',
          );
          browser.assert.not.elementPresent(
            '[data-testid="topology-pp-input"]',
            'AC16: pipeline parallelism is not edited in the dialog',
          );
          browser.getAttribute('[data-testid="topology-mode-select"]', 'disabled', (res) => {
            browser.assert.ok(res.value !== null, 'AC16: topology locked to single node');
          });
          browser.getAttribute('[data-testid="topology-replicas-input"]', 'disabled', (res) => {
            browser.assert.ok(res.value !== null, 'AC16: replicas locked to one');
          });
          browser.getValue('[data-testid="topology-replicas-input"]', (res) => {
            browser.assert.equal(String(res.value), '1', 'AC16: replicas value is one');
          });
          browser.getAttribute('[data-testid="topology-gpu-per-pod"]', 'disabled', (res) => {
            browser.assert.ok(res.value !== null, 'AC16: one accelerator per pod locked');
          });
          browser.getAttribute('[data-testid="topology-priority-select"]', 'disabled', (res) => {
            browser.assert.ok(res.value !== null, 'AC16: priority locked');
          });
          browser.getAttribute('[data-testid="topology-rdma-toggle"]', 'disabled', (res) => {
            browser.assert.ok(res.value !== null, 'AC16: RDMA locked off');
          });
          browser.click('[data-testid="topology-cancel"]');
          browser.click('[data-testid="service-detail-more"]');
          browser.waitForElementPresent('[data-testid="service-detail-scale"]', 10000, 'AC16: detail more menu');
          browser.getAttribute('[data-testid="service-detail-scale"]', 'disabled', (res6) => {
            browser.assert.ok(res6.value !== null, 'AC16: detail scale disabled for a vGPU service');
          });
        });
      });
    });
  },
};