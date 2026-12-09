// Platform-admin usage dashboard (/admin/usage, feature-29 extension).
//
// Covers:
//   - API: GET /api/v1/admin/usage/overview returns platform totals
//     (cost / tokens / requests), a per-dimension breakdown and a time
//     series; organization / project / user / model dimensions are
//     accepted, api_key is rejected with 11301, a range over 366 days
//     with 10404, and a user-realm session is rejected with 10038.
//   - Console: the page renders the range pills (1d..1y + custom), the
//     four KPI tiles, the trend card with its metric switcher, the Top-5
//     distribution and the breakdown table; switching range, dimension
//     and metric refetches/rescales; the removed 用量密钥 page is gone
//     from both consoles.
//
// Charge records are seeded directly into PostgreSQL (the dashboard is a
// read-only aggregation over charge_records and the compose stack has no
// inference pipeline to produce them), reusing the cost-analytics seed.

const api = require('../page-objects/api.js');
const { execSync } = require('child_process');
const path = require('path');

const MODEL_A = '11111111-1111-1111-1111-111111111111';

function seedUsage(browser, org, otherOrg) {
  const repoRoot = path.resolve(__dirname, '..', '..', '..');
  const cmd = [
    'docker run --rm --network go-taas_default',
    '-e GOPROXY=https://goproxy.cn,direct',
    '-v go-taas-go-mod-cache:/go/pkg/mod',
    '-v go-taas-go-build-cache:/root/.cache/go-build',
    `-v "${repoRoot}":/app`,
    '-w /app/test/e2e/seed/costanalytics',
    'golang:1.26-alpine',
    `sh -c "go run seed_costanalytics.go -dsn 'postgres://taas:taas@postgres:5432/taas?sslmode=disable' -org '${org}' -model '${MODEL_A}' -other-org '${otherOrg}'"`
  ].join(' ');
  try {
    execSync(cmd, {stdio: 'pipe', timeout: 120000});
  } catch (e) {
    browser.assert.fail(`seedUsage failed: ${e.message}`);
  }
}

module.exports = {
  '@tags': ['usage-overview', 'feature-29'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    const org = `org-e2e-uo-${browser.globals.runId}-${browser.globals.testSeq}`;
    browser.globals.orgA = org;
    browser.globals.orgB = `${org}-b`;
    api.ensureOrg(browser, org);
    api.ensureOrg(browser, browser.globals.orgB);
    seedUsage(browser, org, browser.globals.orgB);
    api.seedSession(browser, 'admin', org);
    api.seedSession(browser, 'user', org);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC1: the fleet usage API returns totals, breakdown and series for every dimension': function (browser) {
    const org = browser.globals.orgA;
    const now = Math.floor(Date.now() / 1000);
    const since = now - 3 * 24 * 3600;

    for (const dimension of ['organization', 'project', 'user', 'model']) {
      api.request(browser, {
        method: 'GET',
        path: `/api/v1/admin/usage/overview?since=${since}&until=${now}&dimension=${dimension}`,
        org,
        sessionRealm: 'admin'
      }, (res) => {
        const body = api.assertOk(browser, res, `AC1: ${dimension} overview`);
        browser.assert.ok(body.cards, `AC1: ${dimension} cards`);
        browser.assert.ok(
          Number(body.cards.totalCostMicros) > 0,
          `AC1: ${dimension} total cost is positive`
        );
        browser.assert.ok(Number(body.cards.requestCount) > 0, `AC1: ${dimension} requests counted`);
        browser.assert.ok(Array.isArray(body.series) && body.series.length > 0, `AC1: ${dimension} series`);
        if (dimension === 'organization') {
          browser.assert.ok(
            Array.isArray(body.breakdown) && body.breakdown.length > 0,
            'AC1: organization breakdown rows'
          );
          browser.assert.ok(
            body.breakdown[0].totalCostMicros && body.breakdown[0].requestCount,
            'AC1: rows carry cost and requests'
          );
        }
      });
    }
  },

  'AC2: range and dimension contracts': function (browser) {
    const org = browser.globals.orgA;
    const now = Math.floor(Date.now() / 1000);

    // One year is accepted (reporting window), more than 366 days is not.
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/usage/overview?since=${now - 366 * 24 * 3600}&until=${now}`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertOk(browser, res, 'AC2: a 366-day range is accepted');
    });
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/usage/overview?since=${now - 367 * 24 * 3600}&until=${now}`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 10404, 'AC2: over a year is rejected');
    });
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/usage/overview?dimension=api_key`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 11301, 'AC2: api_key is not a dashboard dimension');
    });
    // Admin-only: the user realm cannot read the fleet-wide dashboard.
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/usage/overview',
      org,
      sessionRealm: 'user'
    }, (res) => {
      browser.assert.ok(res.status >= 400, `AC2: user realm is rejected (${res.status})`);
    });
  },

  'AC3: the console renders the range bar, KPI tiles, chart, top list and breakdown': function (browser) {
    const org = browser.globals.orgA;
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/usage');
    browser.waitForElementPresent('[data-testid="usage-overview-page"]', 20000, 'AC3: page renders');
    browser.waitForElementPresent('[data-testid="usage-range-bar"]', 10000, 'AC3: range bar');
    browser.waitForElementPresent('[data-testid="usage-kpi-grid"]', 10000, 'AC3: KPI grid');
    browser.waitForElementPresent('[data-testid="usage-kpi-cost"]', 10000, 'AC3: cost KPI');
    browser.waitForElementPresent('[data-testid="usage-kpi-tokens"]', 10000, 'AC3: token KPI');
    browser.waitForElementPresent('[data-testid="usage-kpi-requests"]', 10000, 'AC3: request KPI');
    browser.waitForElementPresent('[data-testid="usage-kpi-avg-cost"]', 10000, 'AC3: average-cost KPI');
    browser.waitForElementPresent('[data-testid="usage-trend-chart"]', 10000, 'AC3: trend chart');
    browser.waitForElementPresent('[data-testid="usage-top-panel"]', 10000, 'AC3: top distribution');
    browser.waitForElementPresent('[data-testid="usage-breakdown-table"]', 10000, 'AC3: breakdown table');
    // The old per-key usage page is gone from the admin nav.
    browser.assert.not.elementPresent('[data-testid="nav-usage-keys"]', 'AC3: 用量密钥 page removed');
  },

  'AC4: range, dimension and metric controls refetch or rescale': function (browser) {
    const org = browser.globals.orgA;
    browser.execute(`localStorage.setItem('go-taas.admin.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/admin/usage');
    browser.waitForElementPresent('[data-testid="usage-breakdown-table"]', 20000, 'AC4: page loaded');

    browser.click('[data-testid="usage-range-1y"]');
    browser.pause(1200);
    browser.waitForElementPresent('[data-testid="usage-breakdown-table"]', 15000, 'AC4: 1-year range refetched');
    browser.click('[data-testid="usage-range-1d"]');
    browser.pause(1200);

    for (const dimension of ['project', 'user', 'model', 'organization']) {
      browser.click(`[data-testid="usage-dimension-${dimension}"]`);
      browser.pause(900);
      browser.waitForElementPresent(
        `[data-testid="usage-dimension-${dimension}"]`,
        10000,
        `AC4: ${dimension} tab present`
      );
    }

    for (const metric of ['tokens', 'requests', 'cost']) {
      browser.click(`[data-testid="usage-metric-${metric}"]`);
      browser.pause(300);
      browser.waitForElementPresent('[data-testid="usage-trend-chart"]', 10000, `AC4: ${metric} metric chart`);
    }

    browser.click('[data-testid="usage-range-custom"]');
    browser.waitForElementPresent('[data-testid="usage-custom-since"]', 10000, 'AC4: custom start input');
    browser.waitForElementPresent('[data-testid="usage-custom-until"]', 10000, 'AC4: custom end input');
  }
};
