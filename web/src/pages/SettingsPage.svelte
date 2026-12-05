<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type User } from '../api/client';
  import Toggle from '../components/Toggle.svelte';
  import { showToast } from '../stores/state';

  interface Props {
    user: User;
    onupdated: (u: User) => void;
  }

  let { user, onupdated }: Props = $props();

  const COMMON_TIMEZONES = [
    'UTC',
    'Europe/Moscow',
    'Europe/Kaliningrad',
    'Europe/Samara',
    'Asia/Yekaterinburg',
    'Asia/Novosibirsk',
    'Asia/Krasnoyarsk',
    'Asia/Irkutsk',
    'Asia/Vladivostok',
    'Europe/Kyiv',
    'Europe/Minsk',
    'Asia/Almaty',
    'Asia/Tashkent',
    'Asia/Tbilisi',
    'Europe/Berlin',
    'Europe/London',
    'America/New_York',
    'America/Los_Angeles'
  ];

  const initUser = untrack(() => user);
  let timezone = $state(initUser.timezone || 'UTC');
  let language = $state<'ru' | 'en'>(initUser.language || 'ru');
  let notificationsEnabled = $state(initUser.notifications_enabled);
  let silentNotifications = $state(initUser.silent_notifications);
  let snoozeMinutes = $state(initUser.snooze_minutes || 0);
  let saving = $state(false);

  const lang = $derived(language);

  function detectBrowserTimezone() {
    const detected = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (detected) {
      timezone = detected;
    }
  }

  async function saveSettings() {
    saving = true;
    try {
      const res = await api.updateSettings({
        timezone: timezone.trim(),
        language,
        notifications_enabled: notificationsEnabled,
        silent_notifications: silentNotifications,
        snooze_minutes: snoozeMinutes
      });
      onupdated(res.settings);
      showToast(lang === 'en' ? 'Settings saved' : 'Настройки сохранены');
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      saving = false;
    }
  }
</script>

<div class="settings-screen">
  <header class="page-header">
    <h1>{lang === 'en' ? 'Settings' : 'Настройки'}</h1>
  </header>

  <div class="card">
    <div class="status-row">
      <div>
        <div class="row-title">{lang === 'en' ? 'Telegram Bot Chat' : 'Чат с Telegram-ботом'}</div>
        <div class="row-sub">
          {user.chat_id !== 0
            ? lang === 'en'
              ? `Connected (chat #${user.chat_id})`
              : `Подключён (chat #${user.chat_id})`
            : lang === 'en'
              ? 'Not connected yet — send /start in bot'
              : 'Не подключён — отправьте /start боту'}
        </div>
      </div>
      <span class="dot" class:ok={user.chat_id !== 0}></span>
    </div>
  </div>

  <div class="card">
    <div class="form-group">
      <label for="tz-select">{lang === 'en' ? 'Timezone (IANA)' : 'Часовой пояс'}</label>
      <div class="tz-row">
        <input id="tz-select" list="tz-options" class="field" bind:value={timezone} />
        <button type="button" class="auto-btn" onclick={detectBrowserTimezone}>
          {lang === 'en' ? 'Auto' : 'Авто'}
        </button>
      </div>
      <datalist id="tz-options">
        {#each COMMON_TIMEZONES as tz}
          <option value={tz}></option>
        {/each}
      </datalist>
    </div>

    <div class="form-group">
      <label for="lang-select">{lang === 'en' ? 'Language' : 'Язык'}</label>
      <select id="lang-select" class="field" bind:value={language}>
        <option value="ru">Русский</option>
        <option value="en">English</option>
      </select>
    </div>
  </div>

  <div class="card">
    <div class="switch-row">
      <div>
        <div class="row-title">{lang === 'en' ? 'Deliver notifications' : 'Доставка уведомлений'}</div>
        <div class="row-sub">
          {lang === 'en' ? 'Pause all reminders without deleting them' : 'Глобальное включение/пауза всех напоминаний'}
        </div>
      </div>
      <Toggle checked={notificationsEnabled} onchange={(v) => (notificationsEnabled = v)} />
    </div>

    <hr class="sep" />

    <div class="switch-row">
      <div>
        <div class="row-title">{lang === 'en' ? 'Silent mode' : 'Без звука'}</div>
        <div class="row-sub">
          {lang === 'en' ? 'Send Telegram messages silently' : 'Отправлять сообщения в Telegram без звукового сигнала'}
        </div>
      </div>
      <Toggle checked={silentNotifications} onchange={(v) => (silentNotifications = v)} />
    </div>

    <hr class="sep" />

    <div class="form-group" style="margin-bottom: 0">
      <label for="snooze-sel">
        {lang === 'en' ? 'Snooze button under reminder' : 'Кнопка «Отложить» рядом с OK'}
      </label>
      <select id="snooze-sel" class="field" bind:value={snoozeMinutes}>
        <option value={0}>{lang === 'en' ? 'Disabled (only ✓ OK)' : 'Выключена (только ✓ OK)'}</option>
        <option value={5}>+5 мин</option>
        <option value={10}>+10 мин</option>
        <option value={15}>+15 мин</option>
        <option value={30}>+30 мин</option>
        <option value={60}>+60 мин</option>
      </select>
    </div>
  </div>

  <button type="button" class="primary-btn" disabled={saving} onclick={saveSettings}>
    {saving ? '…' : lang === 'en' ? 'Save Settings' : 'Сохранить настройки'}
  </button>
</div>

<style>
  .settings-screen {
    padding-bottom: 95px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .page-header h1 {
    font-size: 26px;
    font-weight: 700;
    margin: 0;
  }
  .card {
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 16px;
    padding: 15px 16px;
  }
  .status-row,
  .switch-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .row-title {
    font-size: 15px;
    font-weight: 600;
    margin-bottom: 2px;
  }
  .row-sub {
    font-size: 12px;
    color: var(--muted, #64748b);
  }
  .dot {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: #f59e0b;
    flex-shrink: 0;
  }
  .dot.ok {
    background: #22c55e;
  }
  .form-group {
    margin-bottom: 12px;
  }
  label {
    display: block;
    font-size: 13px;
    font-weight: 600;
    color: var(--muted, #64748b);
    margin-bottom: 6px;
  }
  .tz-row {
    display: flex;
    gap: 8px;
  }
  .auto-btn {
    border: 1px solid var(--border-color, #cbd5e1);
    background: #f8fafc;
    border-radius: 12px;
    padding: 0 14px;
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
    color: var(--accent, #1d9bf0);
  }
  .sep {
    border: none;
    border-top: 1px solid var(--border-color, #e2e8f0);
    margin: 12px 0;
  }
</style>
