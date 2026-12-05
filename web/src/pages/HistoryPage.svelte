<script lang="ts">
  import { api, type ReminderEvent, type User } from '../api/client';
  import { formatTimestamp, showToast } from '../stores/state';

  interface Props {
    user: User;
  }

  let { user }: Props = $props();

  const lang = $derived(user.language || 'ru');
  let filter = $state<'all' | 'acknowledged' | 'sent' | 'missed'>('all');
  let events = $state<ReminderEvent[]>([]);
  let loading = $state(true);

  async function load(status: string) {
    loading = true;
    try {
      events = await api.listEvents(status, 80);
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    load(filter);
  });

  function badgeInfo(status: ReminderEvent['status']): { text: string; cls: string } {
    const isEn = lang === 'en';
    switch (status) {
      case 'acknowledged':
        return { text: isEn ? '✓ Done' : '✓ Выполнено', cls: 'done' };
      case 'sent':
        return { text: isEn ? 'Waiting OK' : 'Ожидает OK', cls: 'sent' };
      case 'missed':
        return { text: isEn ? 'Missed' : 'Пропущено', cls: 'missed' };
      case 'failed':
        return { text: isEn ? 'Failed' : 'Ошибка доставки', cls: 'failed' };
      default:
        return { text: isEn ? 'Queued' : 'В очереди', cls: 'pending' };
    }
  }
</script>

<div class="history-screen">
  <header class="page-header">
    <h1>{lang === 'en' ? 'History' : 'История'}</h1>
  </header>

  <div class="filter-bar">
    {#each [
      { id: 'all', ru: 'Все', en: 'All' },
      { id: 'acknowledged', ru: 'Выполненные', en: 'Done' },
      { id: 'sent', ru: 'В чате', en: 'Sent' },
      { id: 'missed', ru: 'Пропущенные', en: 'Missed' }
    ] as f}
      <button
        type="button"
        class="pill"
        class:active={filter === f.id}
        onclick={() => (filter = f.id as typeof filter)}
      >
        {lang === 'en' ? f.en : f.ru}
      </button>
    {/each}
  </div>

  {#if loading}
    <div class="hint">{lang === 'en' ? 'Loading…' : 'Загрузка…'}</div>
  {:else if events.length === 0}
    <div class="empty-box">
      <p>{lang === 'en' ? 'No events yet.' : 'Событий в этой категории пока нет.'}</p>
    </div>
  {:else}
    <div class="list">
      {#each events as ev (ev.id)}
        {@const b = badgeInfo(ev.status)}
        <div class="ev-card">
          <div class="ev-row">
            <strong>{ev.reminder_title || `#${ev.reminder_id}`}</strong>
            <span class={`badge ${b.cls}`}>{b.text}</span>
          </div>
          <div class="ev-meta">
            <span>{formatTimestamp(ev.scheduled_at, user.timezone, lang)}</span>
            {#if ev.acknowledged_at}
              <span> · OK {formatTimestamp(ev.acknowledged_at, user.timezone, lang)}</span>
            {/if}
          </div>
          {#if ev.last_error}
            <div class="ev-err">{ev.last_error}</div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .history-screen {
    padding-bottom: 90px;
  }
  .page-header h1 {
    font-size: 26px;
    font-weight: 700;
    margin: 0 0 14px;
  }
  .filter-bar {
    display: flex;
    gap: 6px;
    overflow-x: auto;
    padding-bottom: 4px;
    margin-bottom: 14px;
  }
  .pill {
    border: none;
    border-radius: 999px;
    padding: 8px 14px;
    font-size: 13px;
    font-weight: 600;
    background: var(--card-bg, #ffffff);
    color: var(--muted, #64748b);
    white-space: nowrap;
    cursor: pointer;
  }
  .pill.active {
    background: var(--accent, #1d9bf0);
    color: #ffffff;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .ev-card {
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 14px;
    padding: 13px 15px;
  }
  .ev-row {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    margin-bottom: 5px;
  }
  .ev-meta {
    font-size: 12px;
    color: var(--muted, #64748b);
  }
  .ev-err {
    margin-top: 6px;
    font-size: 12px;
    color: #b91c1c;
  }
  .badge {
    font-size: 11px;
    font-weight: 700;
    padding: 3px 9px;
    border-radius: 999px;
    white-space: nowrap;
  }
  .badge.done {
    background: #dcfce7;
    color: #15803d;
  }
  .badge.sent {
    background: #e0f2fe;
    color: #0369a1;
  }
  .badge.missed {
    background: #fef3c7;
    color: #b45309;
  }
  .badge.failed {
    background: #fee2e2;
    color: #b91c1c;
  }
  .badge.pending {
    background: #f1f5f9;
    color: #475569;
  }
  .empty-box,
  .hint {
    text-align: center;
    padding: 28px 16px;
    color: var(--muted, #64748b);
    font-size: 14px;
  }
</style>
