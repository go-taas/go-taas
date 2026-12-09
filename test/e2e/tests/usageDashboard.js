// Feature-09 usage-dashboard e2e suite (user surface + dashboard API).
//
// The former admin /admin/usage per-key page was replaced by the platform
// usage dashboard (test/e2e/tests/adminUsageOverview.js), so this suite keeps
// the tenant-scoped coverage:
//   - the end-user /usage page renders its own cards and stays on the user
//     surface (AC9);
//   - a user-realm session cannot call the admin dashboard API (AC9);
//   - the dashboard API validates ranges (AC7).

const api = require('../page-objects/api.js');

module.exports = {
  '@tags': ['usage-dashboard', 'feature-09'],

  beforeEach(browser) {
    browser.url(browser.globals.baseUrl + '/');
    browser.globals.testSeq = (browser.globals.testSeq || 0) + 1;
    browser.globals.orgA = `org-e2e-ud-${browser.globals.runId}-${browser.globals.testSeq}`;
    api.ensureOrg(browser, browser.globals.orgA);
    api.seedSession(browser, 'admin', browser.globals.orgA);
    api.seedSession(browser, 'user', browser.globals.orgA);
  },

  afterEach(browser) {
    browser.end();
  },

  'AC9 (surface separation): the user usage page renders on the user surface': function (browser) {
    const org = browser.globals.orgA;
    browser.execute(`localStorage.setItem('go-taas.org-id', '${org}')`);
    browser.url(browser.globals.baseUrl + '/usage');
    browser.waitForElementPresent('[data-testid="usage-dashboard-cards"]', 15000, 'AC9: user usage page renders');
    browser.assert.urlContains('/usage', 'AC9: user route');
  },

  'AC9 (surface separation): a user session cannot call the admin usage APIs': function (browser) {
    const org = browser.globals.orgA;
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/metering/usage-dashboard',
      org,
      sessionRealm: 'user'
    }, (res) => {
      api.assertBusinessError(browser, res, 10038, 'AC9: wrong realm rejected');
    });
    api.request(browser, {
      method: 'GET',
      path: '/api/v1/admin/usage/overview',
      org,
      sessionRealm: 'user'
    }, (res) => {
      browser.assert.ok(res.status >= 400, 'AC9: platform usage overview is admin-only');
    });
  },

  'AC7: the dashboard API validates ranges and answers empty': function (browser) {
    const org = browser.globals.orgA;
    const now = Math.floor(Date.now() / 1000);
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/metering/usage-dashboard?since=${now - 24 * 3600}&until=${now}`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      const body = api.assertOk(browser, res, 'AC7: dashboard');
      browser.assert.ok(body.cards, 'AC7: dashboard returns cards');
      browser.assert.ok(Array.isArray(body.dailyBuckets), 'AC7: dashboard returns dailyBuckets array');
    });
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/metering/usage-dashboard?since=${now}&until=${now - 100}`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 10404, 'AC7: inverted range');
    });
    api.request(browser, {
      method: 'GET',
      path: `/api/v1/admin/metering/usage-dashboard?since=${now - 93 * 24 * 3600}&until=${now}`,
      org,
      sessionRealm: 'admin'
    }, (res) => {
      api.assertBusinessError(browser, res, 10404, 'AC7: over-long range');
    });
  }
};
