import { useRef, useState } from 'react';
import { Alert, App, Button, Empty, Input, Modal, Pagination, Spin } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { errMsg } from '../../api/client';
import { useScope } from '../../api/keys';
import {
  reimbursementPageSize,
  reimbursementQuery,
  useReimbursement,
} from '../../api/transactions';
import type { Transaction, ReimbursementRow } from '../../api/types';
import { DateInput } from '../../components/DatePicker';
import { canModifyTransaction } from '../../domain/permissions';
import { cents, formatMoney, money } from '../../lib/money';
import { useAuth } from '../../stores/auth';

interface Props {
  transaction: Transaction;
  onClose: () => void;
}

export default function ReimbursementModal({ transaction: t, onClose }: Props) {
  const { message } = App.useApp();
  const scope = useScope();
  const user = useAuth((s) => s.user);
  const isExpense = t.kind === 'expense';
  const choosing = isExpense && !t.reimbursement_id;
  const [filters, setFilters] = useState({ keyword: '', start_date: '', end_date: '', page: 1 });
  const [selected, setSelected] = useState<ReimbursementRow>();
  const [undo, setUndo] = useState(false);
  const [error, setError] = useState('');
  const busy = useRef(false);
  const query = useQuery(reimbursementQuery(scope, t.id, choosing, filters));
  const change = useReimbursement(t.id);
  const rows = query.data?.items ?? [];
  const pending = change.isPending;
  const current = rows.find((row) => row.id === selected?.id &&
    row.amount === selected.amount && row.available === selected.available);
  const canUndo = isExpense && t.reimbursement_id && canModifyTransaction(user, t) &&
    rows[0]?.link_id === t.reimbursement_id;
  const search = (values: Partial<typeof filters>) => {
    setSelected(undefined);
    setError('');
    setFilters((old) => ({ ...old, page: 1, ...values }));
  };

  const save = async () => {
    if (busy.current || query.isFetching || query.isError) return;
    if (choosing ? !current : !canUndo || !undo) return;
    busy.current = true;
    setError('');
    try {
      if (choosing && current) {
        await change.mutateAsync({ income: current, amount: t.amount });
      } else if (t.reimbursement_id) {
        await change.mutateAsync({ linkId: t.reimbursement_id });
      }
      if (scope !== useAuth.getState().epoch) return;
      message.success(choosing ? '已报销' : '已撤销报销');
      onClose();
    } catch (reason) {
      if (scope !== useAuth.getState().epoch) return;
      setSelected(undefined);
      setUndo(false);
      setError(errMsg(reason));
      void query.refetch();
    } finally {
      busy.current = false;
    }
  };

  const detail = (row: ReimbursementRow) => (
    <>
      <span className="reimb-line">
        <strong>{row.note || row.category_name || row.account_name}</strong>
        <b>¥{formatMoney(row.amount)}</b>
      </span>
      <span>{row.entry_date} · {row.account_name} · {row.category_name || '未分类'}</span>
      <span>{row.period_key} 账期{isExpense && ` · 已报销 ¥${formatMoney(row.used)}`}</span>
      {isExpense && <span className="reimb-value">{choosing ? '可用' : '计入收入'} ¥{formatMoney(row.available)}</span>}
    </>
  );

  return (
    <Modal
      open
      title={choosing ? '选择报销收入' : '报销详情'}
      width={520}
      centered
      closable={!pending}
      keyboard={!pending}
      mask={{ closable: !pending }}
      onCancel={onClose}
      footer={<div className="reimb-footer">
        {current && <div className="reimb-line">
          <span>报销后计入收入</span>
          <strong>¥{formatMoney(money(cents(current.available) - cents(t.amount)))}</strong>
        </div>}
        {undo && <p>仅撤销这一笔，恢复原账期的支出、预算消耗和等额收入。</p>}
        <div className="reimb-buttons">
          <Button disabled={pending} onClick={onClose}>{choosing || undo ? '取消' : '关闭'}</Button>
          {choosing && <Button type="primary" loading={pending}
            disabled={!current || query.isFetching || query.isError} onClick={save}>确认报销</Button>}
          {canUndo && <Button danger loading={pending} disabled={query.isFetching || query.isError}
            onClick={() => undo ? void save() : setUndo(true)}>{undo ? '确认撤销' : '撤销报销'}</Button>}
        </div>
      </div>}
    >
      <div className="reimb-body">
        <div className="reimb-summary">
          <div className="reimb-line">
            <span>{isExpense ? '报销支出' : '到账收入'} · {t.period_key} 账期</span>
            <strong>¥{formatMoney(t.amount)}</strong>
          </div>
          {t.note && <div>{t.note}</div>}
          {!isExpense && <div>已报销 ¥{formatMoney(t.reimbursed_amount)} · 计入收入 ¥{formatMoney(t.income_effect)}</div>}
        </div>
        {choosing ? <>
          <Input allowClear placeholder="搜索收入备注、账户、分类或平台" value={filters.keyword}
            disabled={pending} onChange={(e) => search({ keyword: e.target.value })} />
          <div className="reimb-dates">
            <DateInput placeholder="开始日期" disabled={pending} value={filters.start_date} onChange={(start_date) => search({ start_date })} />
            <DateInput placeholder="结束日期" disabled={pending} value={filters.end_date} onChange={(end_date) => search({ end_date })} />
          </div>
        </> : <div className="reimb-hint">{isExpense ? '关联收入' : '关联支出'} · 编辑或删除前，请先在支出上撤销报销</div>}
        {(error || query.isError) && <Alert type="warning" showIcon title={error || errMsg(query.error)} />}
        <div className="reimb-list">
          {query.isLoading ? <Spin /> : rows.map((row) => choosing ? (
            <button key={row.id} type="button" className="reimb-item"
              disabled={pending || query.isFetching} aria-pressed={current?.id === row.id}
              onClick={() => { setSelected(row); setError(''); }}>
              {detail(row)}
            </button>
          ) : <div key={row.id} className="reimb-item">{detail(row)}</div>)}
          {query.isSuccess && !rows.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={choosing ? '暂无足额的可用收入，可在到账后记入收入再报销' : '关联已变更，请刷新流水'} />}
        </div>
        <Pagination simple hideOnSinglePage disabled={pending} current={filters.page}
          pageSize={reimbursementPageSize} total={query.data?.total ?? 0}
          onChange={(page) => search({ page })} />
      </div>
    </Modal>
  );
}
