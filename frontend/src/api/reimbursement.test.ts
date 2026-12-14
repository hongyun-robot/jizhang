import { describe, expect, it } from 'vitest';
import { QueryClient } from '@tanstack/react-query';
import { reimbursementQuery } from './transactions';
import { cents, formatMoney, money } from '../lib/money';

describe('报销收入选择', () => {
  const filters = { keyword: '工资', page: 1, start_date: '', end_date: '' };
  it('按分扣减并格式化', () => {
    expect(formatMoney(money(cents('8300.10') - cents('200.11')))).toBe('8,099.99');
  });
  it('分页、支出和登录会话独立，旧响应不能覆盖当前选择', () => {
    const client = new QueryClient();
    const first = reimbursementQuery(1, 2, true, filters);
    const second = reimbursementQuery(1, 2, true, { ...filters, page: 2 });
    client.setQueryData(second.queryKey, 'new');
    client.setQueryData(first.queryKey, 'late');
    expect(client.getQueryData(second.queryKey)).toBe('new');
    expect(client.getQueryData(reimbursementQuery(2, 2, true, filters).queryKey)).toBeUndefined();
    expect(client.getQueryData(reimbursementQuery(1, 3, true, filters).queryKey)).toBeUndefined();
    expect(client.getQueryData(reimbursementQuery(1, 2, false, filters).queryKey)).toBeUndefined();
    client.clear();
  });
});
