import assert from 'node:assert/strict';
import { fixtureApi, login, shot, withFixture } from './support/fixture.mjs';

const base = process.env.REIMBURSEMENT_E2E_BASE ?? 'http://127.0.0.1:5601';
await withFixture(base, async (browser, cleanup) => {
  const api = await fixtureApi(base);
  const page = await browser.newPage({ viewport: { width: 1280, height: 880 } });
  page.setDefaultTimeout(10000);
  await login(page, base);
  const account = (await api('GET', '/accounts')).find((a) => a.name === '测试现金');
  const category = (await api('GET', '/budgets')).categories[0];
  const incomeCategory = await api('POST', '/categories', { kind: 'income', name: '月薪报销测试' });
  cleanup(() => api('DELETE', '/categories/' + incomeCategory.id));
  const before = (await api('GET', '/transactions')).total;
  const create = async (kind, amount, note, entry_date) => {
    const result = await api('POST', '/transactions', { kind, amount, entry_date, note,
      account_id: account.id, category_id: kind === 'expense' ? category.category_id : incomeCategory.id });
    cleanup(() => api('DELETE', '/transactions/' + result.id));
    return result.id;
  };
  const a = await create('expense', '200', '出差高铁票', '2025-09-21');
  const b = await create('expense', '100', '出差住宿', '2025-09-22');
  const route = base + '/records?period_key=2025-09';
  const row = (id) => page.locator('[data-txn-id="' + id + '"]:visible');
  const open = (id) => row(id).getByRole('button', { name: /^报\s*销$/ }).click();
  const modal = page.getByRole('dialog');
  const confirm = modal.getByRole('button', { name: '确认报销' });
  const choose = async (id) => {
    await open(id);
    await modal.getByPlaceholder(/搜索收入/).fill('十月工资');
    await modal.locator('.reimb-item').filter({ hasText: '十月工资' }).click();
  };
  const stats = async (expense, income) => {
    const compare = await api('GET', '/stats/compare?period_key=2025-10');
    assert.equal(Number(compare.current.income), income);
    assert.equal(Number(compare.previous.expense), expense);
    assert.equal(Number((await api('GET', '/budgets?period_key=2025-09')).total.consumed), expense);
    assert.equal(Number((await api('GET', '/closings/preview?period_key=2025-10')).income), income);
  };
  await page.goto(route);
  await open(a);
  await modal.getByText(/暂无足额/).waitFor();
  await modal.getByRole('button', { name: /取\s*消/ }).click();
  await stats(300, 0);
  const salary = await create('income', '8300', '十月工资', '2025-10-05');
  cleanup(async () => {
    const { items } = await api('GET', '/transactions/' + salary + '/reimbursements');
    for (const t of items) await api('DELETE', '/transactions/' + t.id + '/reimbursement/' + t.link_id);
  });
  const balance = async () => (await api('GET', '/accounts')).find((a) => a.id === account.id).balance;
  const booked = await balance();
  await choose(a);
  await modal.getByText('¥8,100.00').waitFor();
  await shot(page, 'reimbursement-desktop');
  let puts = 0;
  page.on('request', (r) => { if (r.method() === 'PUT' && r.url().endsWith('/reimbursement')) puts++; });
  await confirm.dblclick();
  await row(a).getByText(/已报销/).waitFor();
  assert.equal(puts, 1);
  await stats(100, 8100);
  assert.equal(page.url(), route);
  await page.setViewportSize({ width: 360, height: 780 });
  await choose(b);
  await modal.getByText('¥8,000.00').waitFor();
  assert(await modal.evaluate((el) => el.scrollWidth <= el.clientWidth));
  await page.locator('.ant-message-notice').first().waitFor({ state: 'hidden' });
  await shot(page, 'reimbursement-mobile');
  // Simulate another device linking this amount while the picker was open.
  const other = await api('POST', '/transactions', { kind: 'expense', amount: '5', entry_date: '2025-09-09',
    category_id: category.category_id, account_id: account.id, note: '并发核验' });
  try {
    const saved = await api('PUT', '/transactions/' + other.id + '/reimbursement',
      { income_id: salary, income_amount: '8300', expense_amount: '5', available: '8100' });
    try {
      await confirm.click();
      await modal.getByText(/重新核对/).waitFor();
      assert(await confirm.isDisabled());
    } finally {
      await api('DELETE', '/transactions/' + other.id + '/reimbursement/' + saved.link.id);
    }
  } finally {
    await api('DELETE', '/transactions/' + other.id);
  }
  await modal.getByRole('button', { name: /取\s*消/ }).click();
  await modal.waitFor({ state: 'hidden' });
  await choose(b);
  await confirm.click();
  await row(b).getByText(/已报销/).waitFor();
  await stats(0, 8000);
  assert.equal(await balance(), booked);
  assert.equal((await api('GET', '/transactions')).total, before + 3);
  await page.goto(base + '/?period_key=2025-10');
  await page.locator('.recent-note').filter({ hasText: '含报销款' }).waitFor();
  await page.locator('.hero-value').filter({ hasText: '8,000.00' }).waitFor();
  await page.goto(base + '/records?period_key=2025-10');
  await row(salary).getByText(/计入收入.*8,000.00/).waitFor();
  await row(salary).getByText('报销详情').click();
  await modal.getByText('出差高铁票').waitFor();
  await modal.getByText('出差住宿').waitFor();
  await shot(page, 'reimbursement-salary-mobile');
  await page.goto(route);
  await row(a).getByText('报销详情').click();
  await modal.getByRole('button', { name: '撤销报销' }).click();
  await modal.getByText('确认撤销').click();
  await row(a).getByRole('button', { name: /^报\s*销$/ }).waitFor();
  await stats(200, 8200);
  assert.equal(await balance(), booked);
  await api('POST', '/transactions', { kind: 'refund', related_txn_id: b, amount: '20', entry_date: '2025-10-06' }, 409);
  const refund = await api('POST', '/transactions', { kind: 'refund', related_txn_id: a, amount: '20', entry_date: '2025-10-06' });
  try {
    assert.equal(Number((await api('GET', '/stats/compare?period_key=2025-10')).current.expense), -20);
    await api('GET', '/transactions/' + a + '/reimbursement-candidates', undefined, 409);
  } finally { await api('DELETE', '/transactions/' + refund.id); }
  const link = (await api('GET', '/transactions/' + salary + '/reimbursements')).items[0];
  await api('POST', '/closings', { period_key: '2025-09' });
  try {
    await api('DELETE', '/transactions/' + b + '/reimbursement/' + link.link_id, undefined, 409);
    await stats(200, 8200);
  } finally { await api('DELETE', '/closings/2025-09'); }
  const viewer = await fixtureApi(base, 'voucher-viewer');
  await viewer('GET', '/transactions/' + a + '/reimbursement-candidates', undefined, 403);
  const readOnly = await browser.newPage();
  await login(readOnly, base, 'voucher-viewer');
  await readOnly.goto(route);
  await readOnly.locator('.ant-empty-description:visible').first().waitFor();
  assert.equal(await readOnly.getByRole('button', { name: /^报\s*销$/ }).count(), 0);
  await readOnly.close();
  console.log('PASS reimbursement, salary, reversal, refund, closing, owner scope and balances');
}, 'chromium');
