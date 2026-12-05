<script lang="ts">
  import { api, type Reminder, type User } from '../api/client';
  import Toggle from '../components/Toggle.svelte';
  import { formatNextRun, showToast, summarizeSchedule } from '../stores/state';

  interface Props {
    user: User;
    reminders: Reminder[];
    onrefresh: () => Promise<void>;
    oncreate: () => void;
    onedit: (rem: Reminder) => void;
  }

  let { user, reminders, onrefresh, oncreate, onedit }: Props = $props();

  let tab = $state<'active' | 'archived'>('active');
  let busyId = $state<number | null>(null);

  const lang = $derived(user.language || 'ru');
  const activeItems = $derived(reminders.filter((r) => r.enabled));
  const archivedItems = $derived(reminders.filter((r) => !r.enabled));
  const visibleItems = $derived(tab === 'active' ? activeItems : archivedItems);

  async function toggleReminder(rem: Reminder, nextEnabled: boolean) {
    busyId = rem.id;
    try {
      if (nextEnabled) {
        await api.enableReminder(rem.id);
      } else {
        await api.disableReminder(rem.id);
      }
      await onrefresh();
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      busyId = null;
    }
  }
</script>

<div class="screen">
  <header class="page-header">
    <h1>{lang === 'en' ? 'Reminders' : 'Напоминания'}</h1>
  </header>

  {#if user.chat_id === 0}
    <div class="banner">
      <span>💬</span>
      <div>
        <strong>{lang === 'en' ? 'Connect Telegram chat' : 'Подключите чат с ботом'}</strong>
        <p>
          {lang === 'en'
            ? 'Send /start in the bot chat so PingMe can deliver notifications.'
            : 'Отправьте /start в чате бота, чтобы получать уведомления.'}
        </p>
      </div>
    </div>
  {/if}

  <div class="tabs">
    <button
      type="button"
      class="tab-pill"
      class:active={tab === 'active'}
      onclick={() => (tab = 'active')}
    >
      {lang === 'en' ? 'Active' : 'Активные'} · {activeItems.length}
    </button>
    <button
      type="button"
      class="tab-pill"
      class:active={tab === 'archived'}
      onclick={() => (tab = 'archived')}
    >
      {lang === 'en' ? 'Archive' : 'Архив'}{archivedItems.length ? ` · ${archivedItems.length}` : ''}
    </button>
  </div>

  {#if visibleItems.length === 0}
    <div class="empty-card">
      <div class="empty-icon">{tab === 'active' ? '✨' : '🗂️'}</div>
      <h3>
        {tab === 'active'
          ? lang === 'en'
            ? 'No active reminders'
            : 'Нет активных напоминаний'
          : lang === 'en'
            ? 'Archive is empty'
            : 'В архиве пока пусто'}
      </h3>
      <p>
        {tab === 'active'
          ? lang === 'en'
            ? 'Set. Remind. Done. Create your first schedule below.'
            : 'Set. Remind. Done. Создайте первое напоминание кнопкой ниже.'
          : lang === 'en'
            ? 'Paused and completed one-time reminders appear here.'
            : 'Здесь хранятся выключенные и завершённые разовые напоминания.'}
      </p>
    </div>
  {:else}
    <div class="cards">
      {#each visibleItems as rem (rem.id)}
        <div
          class="reminder-card"
          role="button"
          tabindex="0"
          onclick={() => onedit(rem)}
          onkeydown={(e) => e.key === 'Enter' && onedit(rem)}
        >
          <div class="card-main">
            <div class="card-title">{rem.title}</div>
            <div class="card-sub">{summarizeSchedule(rem.schedule_config, lang)}</div>
            <div class="card-next" class:paused={!rem.enabled}>
              {formatNextRun(rem.next_run_at, rem.timezone, rem.enabled, lang)}
            </div>
          </div>
          <Toggle
            checked={rem.enabled}
            disabled={busyId === rem.id}
            label={rem.title}
            onchange={(next) => toggleReminder(rem, next)}
          />
        </div>
      {/each}
    </div>
  {/if}

  <div class="fab-wrap">
    <button type="button" class="primary-btn" onclick={oncreate}>
      + {lang === 'en' ? 'Reminder' : 'Напоминание'}
    </button>
  </div>
</div>

<style>
  .screen {
    padding-bottom: 130px;
  }
  .page-header h1 {
    font-size: 26px;
    font-weight: 700;
    margin: 0 0 14px;
    letter-spacing: -0.02em;
  }
  .banner {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    background: #eff6ff;
    border: 1px solid #bfdbfe;
    color: #1e3a8a;
    border-radius: 14px;
    padding: 12px 14px;
    margin-bottom: 14px;
    font-size: 13px;
  }
  .banner p {
    margin: 3px 0 0;
    color: #1d4ed8;
  }
  .tabs {
    display: flex;
    gap: 8px;
    margin-bottom: 16px;
  }
  .tab-pill {
    border: none;
    border-radius: 999px;
    padding: 9px 18px;
    font-size: 14px;
    font-weight: 600;
    background: transparent;
    color: var(--muted, #64748b);
    cursor: pointer;
    transition: all 0.16s ease;
  }
  .tab-pill.active {
    background: var(--accent, #1d9bf0);
    color: #ffffff;
    box-shadow: 0 2px 8px rgba(29, 155, 240, 0.28);
  }
  .cards {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .reminder-card {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    background: var(--card-bg, #ffffff);
    border-radius: 16px;
    padding: 15px 16px;
    box-shadow: 0 1px 3px rgba(15, 23, 42, 0.05);
    border: 1px solid var(--border-color, #e8eef5);
    cursor: pointer;
    transition: transform 0.12s ease;
  }
  .reminder-card:active {
    transform: scale(0.99);
  }
  .card-main {
    min-width: 0;
  }
  .card-title {
    font-size: 16px;
    font-weight: 700;
    color: var(--text, #0f172a);
    margin-bottom: 3px;
    word-break: break-word;
  }
  .card-sub {
    font-size: 13px;
    color: var(--muted, #64748b);
    margin-bottom: 4px;
  }
  .card-next {
    font-size: 13px;
    font-weight: 500;
    color: #475569;
  }
  .card-next.paused {
    color: #94a3b8;
  }
  .empty-card {
    background: var(--card-bg, #ffffff);
    border-radius: 18px;
    padding: 32px 20px;
    text-align: center;
    border: 1px dashed var(--border-color, #cbd5e1);
  }
  .empty-icon {
    font-size: 32px;
    margin-bottom: 8px;
  }
  .empty-card h3 {
    margin: 0 0 6px;
    font-size: 16px;
  }
  .empty-card p {
    margin: 0;
    font-size: 13px;
    color: var(--muted, #64748b);
  }
  .fab-wrap {
    position: fixed;
    left: 16px;
    right: 16px;
    bottom: calc(68px + env(safe-area-inset-bottom, 0px));
    max-width: 520px;
    margin: 0 auto;
    z-index: 15;
  }
</style>
