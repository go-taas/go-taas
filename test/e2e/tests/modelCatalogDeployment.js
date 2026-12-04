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

// Feature-02 (model-catalog-deployment) e2e suite, run against the compose
// stack gateway. Covers the API-level acceptance criteria of
// docs/design/model-catalog-deployment.md (AC1-AC5, AC8, AC9) plus
// cross-org isolation. AC6/AC7 (deploying->running transitions, fault
// injection) need a k8s cluster with the controller and are covered by the
// controller unit tests; in compose a created service legitimately stays
// `pending` with empty endpoints.

const api = require('../page-objects/api.js');

// Valid image ids come from configs/config.yaml image.registry.
const NVIDIA_IMAGE = 'img-vllm-nvidia-v063';
const ILUVATAR_IMAGE = 'img-vllm-iluvatar-v063';

module.exports = {
  '@tags': ['model', 'infer', 'feature-02'],

  before(browser) {
    // Nothing: each test navigates in beforeEach because afterEach ends
    // the session and a fresh page starts at about:blank, where a
    // cross-origin fetch to the gateway would fail (null origin).
  },

  beforeEach(browser) {
    // Land on the gateway origin so in-page fetch() calls are same-origin.
    // Fresh organizations per run: the compose DB persists between runs, so
    // unique org ids keep every case isolated and repeatable.
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.orgA = `org-e2e-${browser.globals.runId}`;
    browser.globals.orgB = `org-other-${browser.globals.runId}`;
    // Feature #6: the org-scoped APIs validate the org header against the
    // organizations table, so the org ids must exist first.
    api.ensureOrg(browser, browser.globals.orgA);
    api.ensureOrg(browser, browser.globals.orgB);
    // Seed a user-realm session so the protected pages render (feature:
    // unauthenticated pages redirect to login).
    api.seedSession(browser, 'user', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: register model succeeds; duplicate name+version conflicts; new version appends': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-model-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name, version: 'v1', weightPath: `models/${name}/v1/`}
    }, (res) => {
      const created = api.assertOk(browser, res, 'register model v1');
      browser.assert.ok(Boolean(created.modelId), 'AC1: modelId returned');

      // Same name+version again -> 10102 MODEL_EXISTS.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name, version: 'v1', weightPath: `models/${name}/v1/`}
      }, (res2) => {
        api.assertBusinessError(browser, res2, 10102, 'duplicate name+version conflicts');
      });

      // New version of the same name appends and keeps the model id stable.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name, version: 'v2', weightPath: `models/${name}/v2/`}
      }, (res3) => {
        const v2 = api.assertOk(browser, res3, 'register model v2');
        browser.assert.equal(v2.modelId, created.modelId, 'AC1: modelId stable across versions');
      });
    });
  },

  'AC2: getModel returns metadata with versions ordered latest-first': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-versions-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name, version: 'v1', weightPath: `models/${name}/v1/`}
    }, (res) => {
      const created = api.assertOk(browser, res, 'register v1');

      // Ensure a strictly later created_at so the ordering assertion is
      // deterministic even at second granularity.
      browser.pause(1100);

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name, version: 'v2', weightPath: `models/${name}/v2/`}
      }, () => {
        api.request(browser, {
          path: `/api/v1/admin/models/${created.modelId}`,
          org
        }, (res3) => {
          const body = api.assertOk(browser, res3, 'get model');
          const model = body.model || {};
          browser.assert.equal(model.name, name, 'AC2: model name echoed');
          browser.assert.equal(model.latestVersion, 'v2', 'AC2: latestVersion is the newest');
          browser.assert.deepEqual(
            body.versions,
            ['v2', 'v1'],
            'AC2: versions ordered latest-first'
          );
        });
      });
    });
  },

  'AC1: listModels paginates and shows the registered model with its latest version': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-catalog-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name, version: 'v1', weightPath: `models/${name}/v1/`}
    }, (res) => {
      const created = api.assertOk(browser, res, 'register for catalog');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name, version: 'v9', weightPath: `models/${name}/v9/`}
      }, () => {
        api.request(browser, {
          path: '/api/v1/admin/models?page.offset=0&page.limit=20',
          org
        }, (res3) => {
          const body = api.assertOk(browser, res3, 'list models');
          const row = (body.models || []).find((m) => m.modelId === created.modelId);
          browser.assert.ok(row, 'catalog contains the registered model');
          browser.assert.equal(row && row.latestVersion, 'v9', 'catalog shows latest version');
          browser.assert.ok(
            body.pageMeta && Number(body.pageMeta.total) >= 1,
            'pageMeta.total populated'
          );
        });
      });
    });
  },

  'FR1.3: invalid weight paths are rejected syntactically': function (browser) {
    const org = browser.globals.orgA;

    const cases = [
      {weightPath: '', label: 'empty path'},
      {weightPath: '/abs/path', label: 'absolute path'},
      {weightPath: 'models/../etc', label: 'dot-dot segment'}
    ];

    cases.forEach((c) => {
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/models',
        org,
        body: {name: `e2e-badpath-${browser.globals.runId}`, version: 'v1', weightPath: c.weightPath}
      }, (res) => {
        // 10104 MODEL_PATH_INVALID.
        api.assertBusinessError(browser, res, 10104, `weight path: ${c.label}`);
      });
    });
  },

  'AC4: create inference service returns immediately with state=pending': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-deploy-${browser.globals.runId}`;
    const started = Date.now();

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for deploy');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create inference service');
        browser.assert.ok(Boolean(created.serviceId), 'AC4: serviceId returned');
        const elapsed = Date.now() - started;
        browser.assert.ok(
          elapsed < 20000,
          `AC4: create returns without blocking on pods (${elapsed} ms)`
        );

        // AC4 asserts the create call returns immediately without
        // waiting for pods: the service is created in a pre-running
        // state and endpoints stay empty. In compose the controller is
        // running, so it may have already advanced the service from
        // "pending" to "deploying" by the time we read it back — accept
        // either pre-running state, and assert it is not yet running.
        api.request(browser, {
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org
        }, (res3) => {
          const body = api.assertOk(browser, res3, 'get service after create');
          const state = body.service.state;
          browser.assert.ok(
            ['pending', 'deploying'].indexOf(state) !== -1,
            `state is pre-running (pending or deploying), got "${state}"`
          );
          browser.assert.notEqual(state, 'running', 'service is not running yet');
          browser.assert.deepEqual(body.endpoints, [], 'endpoints empty while not running');
          browser.assert.equal(body.service.modelId, model.modelId, 'spec echoes modelId');
          browser.assert.equal(body.service.imageId, NVIDIA_IMAGE, 'spec echoes imageId');
        });
      });
    });
  },

  'AC5: invalid create requests are rejected with validation codes': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-invalid-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for invalid creates');

      const base = {
        modelId: model.modelId,
        modelVersion: 'v1',
        imageId: NVIDIA_IMAGE,
        replicas: '1',
        accelerator: 'nvidia',
        acceleratorType: 'gpu'
      };

      // Unknown model id -> 10101 MODEL_NOT_FOUND.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-unknown-model`, modelId: '00000000-0000-0000-0000-000000000000'})
      }, (res2) => {
        api.assertBusinessError(browser, res2, 10101, 'unknown modelId');
      });

      // replicas 0 -> 10305 INFER_REPLICAS_INVALID.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-zero-replicas`, replicas: '0'})
      }, (res3) => {
        api.assertBusinessError(browser, res3, 10305, 'replicas 0');
      });

      // replicas 101 -> 10305 (upper bound).
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-too-many-replicas`, replicas: '101'})
      }, (res4) => {
        api.assertBusinessError(browser, res4, 10305, 'replicas 101');
      });

      // Unsupported accelerator -> 10306 INFER_ENGINE_UNSUPPORTED.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-tpu`, accelerator: 'tpu'})
      }, (res5) => {
        api.assertBusinessError(browser, res5, 10306, 'accelerator tpu');
      });

      // Image accelerator differs from request accelerator -> 10204 IMAGE_INCOMPATIBLE.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-mismatch`, imageId: ILUVATAR_IMAGE})
      }, (res6) => {
        api.assertBusinessError(browser, res6, 10204, 'image/accelerator mismatch');
      });

      // Unknown image id -> 10201 IMAGE_NOT_FOUND.
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: Object.assign({}, base, {name: `${name}-unknown-image`, imageId: 'img-does-not-exist'})
      }, (res7) => {
        api.assertBusinessError(browser, res7, 10201, 'unknown imageId');
      });
    });
  },

  'AC8: scale changes desired replicas without touching other spec fields': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-scale-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for scale');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create service for scale');

        api.request(browser, {
          method: 'POST',
          path: `/api/v1/admin/inference-services/${created.serviceId}:scale`,
          org,
          body: {replicas: '5'}
        }, (res3) => {
          api.assertOk(browser, res3, 'scale to 5');

          api.request(browser, {
            path: `/api/v1/admin/inference-services/${created.serviceId}`,
            org
          }, (res4) => {
            const body = api.assertOk(browser, res4, 'get after scale');
            browser.assert.equal(body.service.replicas, 5, 'AC8: desired replicas updated to 5');
            browser.assert.equal(body.service.imageId, NVIDIA_IMAGE, 'AC8: image unchanged');
            browser.assert.equal(body.service.modelVersion, 'v1', 'AC8: model version unchanged');
          });
        });

        // Scaling to 0 is rejected with the replicas-invalid code.
        api.request(browser, {
          method: 'POST',
          path: `/api/v1/admin/inference-services/${created.serviceId}:scale`,
          org,
          body: {replicas: '0'}
        }, (res5) => {
          api.assertBusinessError(browser, res5, 10305, 'scale to 0 rejected');
        });
      });
    });
  },

  'AC3+AC9: delete model is guarded while referenced, then unblocked after service delete; service delete is idempotent': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-guard-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for guard');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create referencing service');

        // Delete model while referenced -> 10101 naming the blocking service.
        api.request(browser, {
          method: 'DELETE',
          path: `/api/v1/admin/models/${model.modelId}`,
          org
        }, (res3) => {
          const err = api.assertBusinessError(browser, res3, 10101, 'delete guarded model');
          browser.assert.ok(
            err.message.indexOf(name) !== -1,
            `AC3: error names the blocking service (got "${err.message}")`
          );
        });

        // Delete the service, then the model delete must succeed.
        api.request(browser, {
          method: 'DELETE',
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org
        }, (res4) => {
          api.assertOk(browser, res4, 'delete service');

          // Idempotent second delete (AC9).
          api.request(browser, {
            method: 'DELETE',
            path: `/api/v1/admin/inference-services/${created.serviceId}`,
            org
          }, (res5) => {
            api.assertOk(browser, res5, 'second service delete is idempotent');
          });

          // Terminated services disappear from the default list view (AC9).
          api.request(browser, {
            path: '/api/v1/admin/inference-services?page.offset=0&page.limit=20',
            org
          }, (res6) => {
            const body = api.assertOk(browser, res6, 'list after delete');
            const stillListed = (body.services || []).some((s) => s.serviceId === created.serviceId);
            browser.assert.equal(stillListed, false, 'AC9: terminated service hidden from default list');
          });

          // Model delete now unblocked (FR6.3).
          api.request(browser, {
            method: 'DELETE',
            path: `/api/v1/admin/models/${model.modelId}`,
            org
          }, (res7) => {
            api.assertOk(browser, res7, 'model delete after service termination');
          });
        });
      });
    });
  },

  'isolation: inference services of another organization are not visible (10301)': function (browser) {
    const orgA = browser.globals.orgA;
    const orgB = browser.globals.orgB;
    const name = `e2e-isolation-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org: orgA,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model in org A');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org: orgA,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create service in org A');

        // Cross-org get -> 10301 INFER_SERVICE_NOT_FOUND.
        api.request(browser, {
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org: orgB
        }, (res3) => {
          api.assertBusinessError(browser, res3, 10301, 'cross-org get');
        });

        // Cross-org list never leaks the service.
        api.request(browser, {
          path: '/api/v1/admin/inference-services?page.offset=0&page.limit=20',
          org: orgB
        }, (res4) => {
          const body = api.assertOk(browser, res4, 'cross-org list');
          const leaked = (body.services || []).some((s) => s.serviceId === created.serviceId);
          browser.assert.equal(leaked, false, 'org B list does not leak org A services');
        });

        // Cross-org scale -> 10301.
        api.request(browser, {
          method: 'POST',
          path: `/api/v1/admin/inference-services/${created.serviceId}:scale`,
          org: orgB,
          body: {replicas: '3'}
        }, (res5) => {
          api.assertBusinessError(browser, res5, 10301, 'cross-org scale');
        });

        // Cross-org delete -> 10301.
        api.request(browser, {
          method: 'DELETE',
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org: orgB
        }, (res6) => {
          api.assertBusinessError(browser, res6, 10301, 'cross-org delete');
        });

        // The service is untouched in its owning org.
        api.request(browser, {
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org: orgA
        }, (res7) => {
          const body = api.assertOk(browser, res7, 'owning-org get after cross-org attempts');
          browser.assert.equal(body.service.replicas, 1, 'replicas untouched by foreign scale attempt');
        });
      });
    });
  },

  'list inference services shows the created service for the owning org': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-listsvc-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for list');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '2',
          accelerator: 'nvidia',
          acceleratorType: 'gpu'
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create service for list');

        api.request(browser, {
          path: '/api/v1/admin/inference-services?page.offset=0&page.limit=20',
          org
        }, (res3) => {
          const body = api.assertOk(browser, res3, 'list services');
          const row = (body.services || []).find((s) => s.serviceId === created.serviceId);
          browser.assert.ok(row, 'list contains the created service');
          browser.assert.equal(row && row.name, name, 'list row echoes name');
          browser.assert.equal(row && row.state, 'pending', 'list row state pending in compose');
          browser.assert.ok(
            body.pageMeta && Number(body.pageMeta.total) >= 1,
            'pageMeta.total populated'
          );
        });
      });
    });
  },

  'env: environment variables are accepted for single and PD services and per role': function (browser) {
    const org = browser.globals.orgA;
    const single = `e2e-env-single-${browser.globals.runId}`;
    const pd = `e2e-env-pd-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${single}-model`, version: 'v1', weightPath: `models/${single}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for env');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name: single,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu',
          env: {VLLM_USE_V1: '1', HF_HOME: '/models/hf'}
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create single-node service with env');

        api.request(browser, {
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org
        }, (res3) => {
          const detail = api.assertOk(browser, res3, 'read single-node service env');
          browser.assert.deepEqual(detail.env, {VLLM_USE_V1: '1', HF_HOME: '/models/hf'},
            'single-node env round-trips');

          api.request(browser, {
            method: 'POST',
            path: '/api/v1/admin/inference-services',
            org,
            body: {
              name: pd,
              modelId: model.modelId,
              modelVersion: 'v1',
              imageId: NVIDIA_IMAGE,
              replicas: '1',
              accelerator: 'nvidia',
              acceleratorType: 'gpu',
              topology: 'pd',
              prefillReplicas: '1',
              decodeReplicas: '1',
              env: {VLLM_USE_V1: '1'},
              roleEngineArgs: [
                {role: 'decode', env: {VLLM_USE_V1: '0', DECODE_ONLY: '1'}}
              ]
            }
          }, (res4) => {
            const pdCreated = api.assertOk(browser, res4, 'create PD service with role env');

            api.request(browser, {
              path: `/api/v1/admin/inference-services/${pdCreated.serviceId}`,
              org
            }, (res5) => {
              const detail2 = api.assertOk(browser, res5, 'read PD service env');
              browser.assert.deepEqual(detail2.env, {VLLM_USE_V1: '1'}, 'PD shared env round-trips');
              const decode = (detail2.roleEngineArgs || []).find((r) => r.role === 'decode');
              browser.assert.ok(decode, 'PD decode role is returned');
              browser.assert.deepEqual(decode && decode.env,
                {VLLM_USE_V1: '0', DECODE_ONLY: '1'}, 'PD decode role env round-trips');

              // A variable Kubernetes owns is refused (10318).
              api.request(browser, {
                method: 'POST',
                path: '/api/v1/admin/inference-services',
                org,
                body: {
                  name: `e2e-env-bad-${browser.globals.runId}`,
                  modelId: model.modelId,
                  modelVersion: 'v1',
                  imageId: NVIDIA_IMAGE,
                  replicas: '1',
                  accelerator: 'nvidia',
                  acceleratorType: 'gpu',
                  env: {HOSTNAME: 'spoofed'}
                }
              }, (res6) => {
                api.assertBusinessError(browser, res6, 10318, 'reserved env name');
              });
            });
          });
        });
      });
    });
  },

  'create form: required, defaulted and optional fields are marked and the sections are separated': function (browser) {
    const org = browser.globals.orgA;
    // The form lives on the inference-services page; the session seeded in
    // beforeEach is an admin-realm one only for the API cases, so give the
    // page an admin session here as the other UI suites do.
    api.seedSession(browser, 'admin', org);
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/inference-services');
    browser.waitForElementPresent('[data-testid="create-service"]', 15000, 'create form: page loaded');
    browser.click('[data-testid="create-service"]');
    browser.waitForElementPresent('[data-testid="deploy-panel"]', 15000, 'create form: panel opened');

    // FR3.5: the three tiers are explained once and shown per field.
    browser.waitForElementPresent('[data-testid="deploy-legend"]', 5000, 'create form: legend');
    ['required', 'defaulted', 'optional'].forEach((kind) => {
      browser.assert.elementsCount(
        `[data-testid="deploy-legend"] [data-testid="req-flag-${kind}"]`,
        1,
        `create form: legend explains "${kind}"`,
      );
    });
    ['deploy-model', 'deploy-image', 'deploy-name'].forEach((field) => {
      browser.assert.elementsCount(
        `label[for="${field}"] [data-testid="req-flag-required"]`,
        1,
        `create form: ${field} is marked required`,
      );
    });
    browser.assert.elementsCount(
      'label[for="deploy-card-type"] [data-testid="req-flag-optional"]',
      1,
      'create form: card type is marked optional',
    );
    browser.assert.elementsCount(
      'label[for="deploy-cpu"] [data-testid="req-flag-defaulted"]',
      1,
      'create form: CPU request is marked defaulted',
    );

    // FR3.5: the form is a short list of numbered, rule-separated blocks.
    // The shared-GPU choice is the second block: with a slice selected it
    // fixes the rest of the service shape, so it is decided before the scale
    // and pod sections it constrains.
    const sections = [
      'basics',
      'shared-gpu',
      'scale',
      'pod',
      'engine',
      'autoscaling',
    ];
    sections.forEach((name, i) => {
      const selector = `[data-testid="deploy-section-${name}"]`;
      browser.waitForElementPresent(selector, 5000, `create form: section "${name}"`);
      browser.execute(
        function (sel, isFirst) {
          const el = document.querySelector(sel);
          const style = getComputedStyle(el);
          return {
            border: `${style.borderTopWidth} ${style.borderTopStyle}`,
            first: isFirst,
          };
        },
        [selector, i === 0],
        (res) => {
          browser.assert.equal(
            res.value.border,
            res.value.first ? '0px none' : '1px solid',
            `create form: section "${name}" ${res.value.first ? 'has no divider' : 'has a divider'}`,
          );
        },
      );
    });

    // FR3.5: what is still missing is stated next to the submit button
    // instead of only surfacing as a server error after the round trip.
    browser.getAttribute('[data-testid="form-required-status"]', 'class', (res) => {
      browser.assert.ok(
        String(res.value || '').includes('pending'),
        'create form: name still empty, so the status reports work outstanding',
      );
    });
    browser.setValue('[data-testid="deploy-name-input"]', `e2e-form-${browser.globals.runId}`);
    browser.getAttribute('[data-testid="form-required-status"]', 'class', (res) => {
      browser.assert.ok(
        String(res.value || '').includes('ready'),
        'create form: a filled name completes every required field',
      );
    });
    // Nothing is submitted: the case checks the form, not the service.
    browser.click('[data-testid="deploy-panel-close"]');
  },

  'model download form: the same requirement tiers and blocks as the deploy form': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'admin', org);
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/models');
    browser.waitForElementPresent('[data-testid="toggle-download-form"]', 15000, 'download form: page loaded');
    browser.click('[data-testid="toggle-download-form"]');
    browser.waitForElementPresent('[data-testid="download-form"]', 10000, 'download form: opened');

    // FR3.5 applied to the second admin form: legend, per-field tiers, and
    // two rule-separated blocks.
    ['required', 'defaulted', 'optional'].forEach((kind) => {
      browser.assert.elementsCount(
        `[data-testid="download-legend"] [data-testid="req-flag-${kind}"]`,
        1,
        `download form: legend explains "${kind}"`,
      );
    });
    ['download-source', 'download-name', 'download-version'].forEach((field) => {
      browser.assert.elementsCount(
        `label[for="${field}"] [data-testid="req-flag-defaulted"], ` +
          `label[for="${field}"] [data-testid="req-flag-optional"]`,
        1,
        `download form: ${field} is not marked required`,
      );
    });
    browser.assert.elementsCount(
      'label[for="download-hub-model-id"] [data-testid="req-flag-required"]',
      1,
      'download form: the hub model id is required',
    );
    ['source', 'catalog'].forEach((name) => {
      browser.waitForElementPresent(
        `[data-testid="download-section-${name}"]`,
        5000,
        `download form: section "${name}"`,
      );
    });

    // The one required input drives the action-row checklist.
    browser.getAttribute('[data-testid="form-required-status"]', 'class', (res) => {
      browser.assert.ok(
        String(res.value || '').includes('pending'),
        'download form: empty hub id reports work outstanding',
      );
    });
    browser.setValue('[data-testid="download-hub-model-id"]', 'Qwen/Qwen2.5-0.5B-Instruct');
    browser.getAttribute('[data-testid="form-required-status"]', 'class', (res) => {
      browser.assert.ok(
        String(res.value || '').includes('ready'),
        'download form: a valid hub id completes every required field',
      );
    });
    // Nothing is started: the case checks the form, not the download.
    browser.click('[data-testid="toggle-download-form"]');
  },

  'rdma: an RDMA request round-trips and a bad device count is refused': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-rdma-${browser.globals.runId}`;

    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`}
    }, (res) => {
      const model = api.assertOk(browser, res, 'register model for rdma');

      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu',
          topology: 'multinode',
          tensorParallelSize: '2',
          rdma: {enabled: true, devices: 2}
        }
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'create service with rdma');

        api.request(browser, {
          path: `/api/v1/admin/inference-services/${created.serviceId}`,
          org
        }, (res3) => {
          const detail = api.assertOk(browser, res3, 'read rdma request');
          browser.assert.equal(detail.rdma && detail.rdma.enabled, true, 'rdma enabled round-trips');
          browser.assert.equal(detail.rdma && String(detail.rdma.devices), '2', 'device count round-trips');

          // More devices than one pod may take is refused (10324).
          api.request(browser, {
            method: 'POST',
            path: '/api/v1/admin/inference-services',
            org,
            body: {
              name: `e2e-rdma-bad-${browser.globals.runId}`,
              modelId: model.modelId,
              modelVersion: 'v1',
              imageId: NVIDIA_IMAGE,
              replicas: '1',
              accelerator: 'nvidia',
              acceleratorType: 'gpu',
              rdma: {enabled: true, devices: 99}
            }
          }, (res4) => {
            api.assertBusinessError(browser, res4, 10324, 'rdma device count');
          });
        });
      });
    });
  },

  'engine template form: the create form expands in place above the list, not in a modal': function (browser) {
    const org = browser.globals.orgA;
    api.seedSession(browser, 'admin', org);
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/engine-templates');
    browser.waitForElementPresent('[data-testid="engine-templates-page"]', 15000, 'templates: page loaded');
    browser.waitForElementPresent(
      '[data-testid="engine-templates-table"], [data-testid="engine-templates-empty"]',
      10000,
      'templates: list region',
    );
    // The form drops down above the list: same inline-panel pattern as the
    // storage page's create forms, no modal overlay.
    browser.click('[data-testid="engine-template-create"]');
    browser.waitForElementPresent('[data-testid="engine-template-panel"]', 10000, 'templates: inline panel');
    browser.waitForElementPresent('[data-testid="tpl-name"]', 10000, 'templates: name field in the panel');
    // The submit row is the storage page's action row (right-aligned with a
    // rule), not the dialog-only one that would render unstyled in a panel.
    browser.assert.elementPresent(
      '[data-testid="engine-template-panel"] .deploy-actions [data-testid="tpl-save"]',
      'templates: save button in the storage-style action row',
    );
    browser.assert.not.elementPresent(
      '[data-testid="engine-template-panel"] .dialog-actions',
      'templates: the dialog-only action row is not used inline',
    );
    browser.assert.not.elementPresent(
      '[data-testid="engine-template-dialog"]',
      'templates: no modal dialog opened',
    );
    browser.assert.not.elementPresent('.dialog-backdrop', 'templates: no modal backdrop');
    // The header button cancels the panel without leaving the page.
    browser.click('[data-testid="engine-template-create"]');
    browser.assert.not.elementPresent(
      '[data-testid="engine-template-panel"]',
      'templates: panel closed from the header button',
    );
  },

  'service detail: the catalog image by name, one compact action group and lifecycle actions': function (browser) {
    const org = browser.globals.orgA;
    const name = `e2e-detail-${browser.globals.runId}`;
    api.seedSession(browser, 'admin', org);
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    api.request(browser, {
      method: 'POST',
      path: '/api/v1/admin/models',
      org,
      body: {name: `${name}-model`, version: 'v1', weightPath: `models/${name}/`},
    }, (res) => {
      const model = api.assertOk(browser, res, 'detail: register model');
      api.request(browser, {
        method: 'POST',
        path: '/api/v1/admin/inference-services',
        org,
        body: {
          name,
          modelId: model.modelId,
          modelVersion: 'v1',
          imageId: NVIDIA_IMAGE,
          replicas: '1',
          accelerator: 'nvidia',
          acceleratorType: 'gpu',
        },
      }, (res2) => {
        const created = api.assertOk(browser, res2, 'detail: create service');
        browser.url(browser.globals.baseUrl + `/admin/inference-services/${created.serviceId}`);
        browser.waitForElementPresent('[data-testid="service-detail-name"]', 15000, 'detail: page');
        // The spec shows the catalog image as name:tag, not the opaque id.
        browser.getText('[data-testid="service-image"]', (res3) => {
          const text = String(res3.value || '');
          browser.assert.ok(text.includes(':'), `detail: image reference shown (${text})`);
          browser.assert.ok(
            !text.startsWith('img-'),
            `detail: image id is not shown instead of the name (${text})`,
          );
        });
        // Long mono values (the image reference) must wrap inside their own
        // grid cell: the columns keep their gap and the value never prints
        // over the accelerator column next to it.
        browser.execute(function () {
          const grid = document.querySelector('[data-testid="service-image"]').closest('.detail-grid');
          const items = [...grid.querySelectorAll('.detail-item')];
          const imageItem = document.querySelector('[data-testid="service-image"]').closest('.detail-item');
          const accelItem = items.find((it) => it.textContent.includes('加速卡') || it.textContent.includes('Accelerator'));
          const gap = parseFloat(getComputedStyle(grid).columnGap || '0');
          const overlaps = accelItem && imageItem
            ? imageItem.getBoundingClientRect().right > accelItem.getBoundingClientRect().left + 1
            : true;
          return { gap, overlaps, wrap: getComputedStyle(document.querySelector('[data-testid="service-image"]')).overflowWrap };
        }, [], (res) => {
          const v = res.value || {};
          browser.assert.ok(v.gap >= 20, `detail: spec columns keep a real gap (${v.gap}px)`);
          browser.assert.equal(v.overlaps, false, 'detail: the image value stays inside its column');
          browser.assert.equal(v.wrap, 'anywhere', 'detail: long values break inside their cell');
        });
        // Logs, metrics and the parameter editor sit in one group on the
        // right together with the lifecycle menu.
        browser.assert.elementPresent(
          '[data-testid="service-detail-actions"] [data-testid="service-logs-link"]',
          'detail: logs action inside the header group',
        );
        browser.assert.elementPresent(
          '[data-testid="service-detail-actions"] [data-testid="service-engine-args-edit"]',
          'detail: parameter editor inside the header group',
        );
        // Logs and metrics are grouped icon buttons with tooltips, not text
        // links competing with the primary actions.
        browser.assert.elementPresent(
          '[data-testid="service-detail-links"] [data-testid="service-logs-link"] svg',
          'detail: logs link is an icon button',
        );
        browser.assert.elementPresent(
          '[data-testid="service-detail-links"] [data-testid="service-metrics-link"] svg',
          'detail: metrics link is an icon button',
        );
        browser.getAttribute('[data-testid="service-logs-link"]', 'title', (res) => {
          browser.assert.ok(Boolean(res.value), 'detail: logs icon has a tooltip');
        });
        // The endpoint panel and the access-policy panel keep the same rhythm
        // as every other sibling panel pair.
        browser.execute(function () {
          const endpoints = document.querySelector('[data-testid="service-endpoints-card"]');
          const access = document.querySelector('[data-testid="access-policy-card"]');
          return endpoints && access
            ? Math.round(access.getBoundingClientRect().top - endpoints.getBoundingClientRect().bottom)
            : -1;
        }, [], (res) => {
          browser.assert.ok(
            Number(res.value) >= 12,
            `detail: endpoints and access policy keep panel spacing (${res.value}px)`,
          );
        });
        // Choosing "restricted" alone must not persist (the server rejects an
        // empty restricted policy): the editor appears and the choice is
        // saved only once the first subject is added.
        browser.execute(`(() => {
          const select = document.querySelector('[data-testid="access-mode"]');
          select.value = 'restricted';
          select.dispatchEvent(new Event('change', { bubbles: true }));
          return true;
        })()`, [], () => {});
        browser.waitForElementPresent('[data-testid="access-subject-picker"]', 10000, 'detail: subject picker');
        browser.assert.not.elementPresent(
          '[data-testid="access-policy-error"]',
          'detail: staging restricted mode does not send an invalid policy',
        );
        browser.waitForElementPresent('[data-testid="access-empty"]', 10000, 'detail: needs-subject hint');
        // The subject is chosen by name from a searchable combobox, not typed
        // as an id: open the picker, search the platform users and pick one.
        browser.execute(`(() => {
          const type = document.querySelector('[data-testid="access-subject-type"]');
          type.value = 'user';
          type.dispatchEvent(new Event('change', { bubbles: true }));
          return true;
        })()`, [], () => {});
        browser.click('[data-testid="access-subject-search"]');
        browser.waitForElementPresent('[data-testid="access-subject-options"]', 10000, 'detail: picker options');
        browser.waitForElementPresent(
          '[data-testid^="access-option-"]',
          10000,
          'detail: a user to pick',
        );
        // The floating list must carry its own opaque surface and readable
        // text: an undefined surface token once fell back to white, leaving
        // light text on it invisible (and the hover tint white-on-white).
        browser.execute(function () {
          const parse = (c) => {
            const m = c.match(/rgba?\(([^)]+)\)/);
            if (!m) return null;
            const p = m[1].split(',').map(Number);
            return { r: p[0], g: p[1], b: p[2], a: p.length > 3 ? p[3] : 1 };
          };
          const over = (fg, bg) => ({
            r: fg.r * fg.a + bg.r * (1 - fg.a),
            g: fg.g * fg.a + bg.g * (1 - fg.a),
            b: fg.b * fg.a + bg.b * (1 - fg.a),
            a: 1,
          });
          const lum = (c) => {
            const f = (v) => {
              v /= 255;
              return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
            };
            return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b);
          };
          const ratio = (a, b) => {
            const l1 = lum(a);
            const l2 = lum(b);
            return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
          };
          const list = document.querySelector('[data-testid="access-subject-options"]');
          const option = document.querySelector('[data-testid^="access-option-"]');
          const name = option.querySelector('.subject-option-name');
          const meta = option.querySelector('.subject-option-meta');
          const listBg = parse(getComputedStyle(list).backgroundColor);
          const rowBg = over(parse(getComputedStyle(option).backgroundColor), listBg);
          return {
            listBg: getComputedStyle(list).backgroundColor,
            nameRatio: ratio(parse(getComputedStyle(name).color), rowBg),
            metaRatio: ratio(parse(getComputedStyle(meta).color), rowBg),
          };
        }, [], (res) => {
          const v = res.value || {};
          browser.assert.ok(
            !String(v.listBg).includes('255, 255, 255'),
            `detail: the options list has an opaque dark surface (${v.listBg})`,
          );
          browser.assert.ok(v.nameRatio >= 4.5, `detail: option name contrast (${v.nameRatio})`);
          browser.assert.ok(v.metaRatio >= 4.5, `detail: option meta contrast (${v.metaRatio})`);
        });
        browser.click('[data-testid^="access-option-"]');
        browser.waitForElementPresent('[data-testid="access-policy-saved"]', 15000, 'detail: restricted policy saved');
        browser.assert.elementPresent('[data-testid="access-subjects"]', 'detail: saved subject listed');
        browser.assert.not.elementPresent('[data-testid="access-policy-error"]', 'detail: no access error');
        // Back to everyone: the policy clears.
        browser.execute(`(() => {
          const select = document.querySelector('[data-testid="access-mode"]');
          select.value = 'everyone';
          select.dispatchEvent(new Event('change', { bubbles: true }));
          return true;
        })()`, [], () => {});
        browser.waitForElementNotPresent('[data-testid="access-subjects"]', 15000, 'detail: open policy cleared subjects');
        browser.waitForElementPresent('[data-testid="access-policy-saved"]', 15000, 'detail: open policy saved');
        // The adjust-spec dialog no longer exposes tensor/pipeline
        // parallelism: they are engine flags and the dialog derives them.
        browser.click('[data-testid="service-topology-edit"]');
        browser.waitForElementPresent('[data-testid="topology-dialog"]', 10000, 'detail: topology dialog');
        browser.assert.not.elementPresent(
          '[data-testid="topology-tp-input"]',
          'detail: tensor parallelism is not edited in the dialog',
        );
        browser.assert.not.elementPresent(
          '[data-testid="topology-pp-input"]',
          'detail: pipeline parallelism is not edited in the dialog',
        );
        browser.waitForElementPresent(
          '[data-testid="topology-parallel-derived"]',
          'detail: the dialog states the derived parallelism',
        );
        browser.click('[data-testid="topology-cancel"]');
        // A whole-card service may still be scaled and autoscaled.
        browser.click('[data-testid="service-detail-more"]');
        browser.waitForElementPresent('[data-testid="service-detail-scale"]', 10000, 'detail: more menu');
        browser.getAttribute('[data-testid="service-detail-scale"]', 'disabled', (res4) => {
          browser.assert.equal(res4.value, null, 'detail: scale enabled for a whole-card service');
        });
      });
    });
  },
};
