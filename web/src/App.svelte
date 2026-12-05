<script lang="ts">
  import { onMount } from 'svelte';
  import { api, getTelegramInitData, setSessionToken, type Reminder, type User } from './api/client';
  import BottomNav from './components/BottomNav.svelte';
  import EditorPage from './pages/EditorPage.svelte';
  import HistoryPage from './pages/HistoryPage.svelte';
  import RemindersPage from './pages/RemindersPage.svelte';
  import SettingsPage from './pages/SettingsPage.svelte';
  import {
    currentScreen,
    currentUser,
    editingReminder,
    remindersList,
    showToast,
    toastMessage,
    type Screen
  } from './stores/state';

  let loading = $state(true);
  let authError = $state('');
  let manualInitData = $state('');

  async function refreshReminders() {
    const items = await api.listReminders('all');
    remindersList.set(items);
  }

  async function bootstrapAuth(customInitData?: string) {
    loading = true;
    authError = '';
    try {
      const browserTZ = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
      const initData = customInitData ?? getTelegramInitData();

      if (initData) {
        const res = await api.authTelegram(initData, browserTZ);
        currentUser.set(res.user);
      } else {
        // Try existing stored Bearer token first
        try {
          const s = await api.getSettings();
          currentUser.set(s.settings);
        } catch {
          setSessionToken('');
          authError =
            'Откройте приложение внутри Telegram (через кнопку в боте) или войдите в dev-режиме при локальной разработке.';
          loading = false;
          return;
        }
      }
      await refreshReminders();
    } catch (e) {
      authError = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    const tg = (window as unknown as {
      Telegram?: { WebApp?: { ready?: () => void; expand?: () => void } };
    }).Telegram?.WebApp;
    tg?.ready?.();
    tg?.expand?.();
    bootstrapAuth();
  });

  function openCreate() {
    editingReminder.set(null);
    currentScreen.set('editor');
  }

  function openEdit(rem: Reminder) {
    editingReminder.set(rem);
    currentScreen.set('editor');
  }

  async function handleSaved() {
    await refreshReminders();
    editingReminder.set(null);
    currentScreen.set('reminders');
  }

  function selectScreen(sc: Screen) {
    editingReminder.set(null);
    currentScreen.set(sc);
  }

  function updateUser(u: User) {
    currentUser.set(u);
  }
</script>

<main class="app-shell">
  {#if $toastMessage}
    <div class="toast">{$toastMessage}</div>
  {/if}

  {#if loading}
    <div class="center-card">
      <div class="brand">PingMe</div>
      <div class="slogan">Set. Remind. Done.</div>
      <p class="muted">Загрузка…</p>
    </div>
  {:else if authError || !$currentUser}
    <div class="center-card">
      <div class="brand">PingMe</div>
      <div class="slogan">Set. Remind. Done.</div>
      <p class="err-box">{authError}</p>
      <div class="dev-login">
        <input
          type="text"
          class="field"
          placeholder="initData или 'dev' (если включён DEV_ALLOW_MOCK_AUTH)"
          bind:value={manualInitData}
        />
        <button
          type="button"
          class="primary-btn"
          onclick={() => bootstrapAuth(manualInitData.trim() || 'dev')}
        >
          Войти
        </button>
      </div>
    </div>
  {:else}
    {#if $currentScreen === 'editor'}
      <EditorPage
        user={$currentUser}
        editing={$editingReminder}
        onsaved={handleSaved}
        oncancel={() => currentScreen.set('reminders')}
      />
    {:else if $currentScreen === 'history'}
      <HistoryPage user={$currentUser} />
    {:else if $currentScreen === 'settings'}
      <SettingsPage user={$currentUser} onupdated={updateUser} />
    {:else}
      <RemindersPage
        user={$currentUser}
        reminders={$remindersList}
        onrefresh={refreshReminders}
        oncreate={openCreate}
        onedit={openEdit}
      />
    {/if}

    {#if $currentScreen !== 'editor'}
      <BottomNav
        active={$currentScreen}
        lang={$currentUser.language || 'ru'}
        onselect={selectScreen}
      />
    {/if}
  {/if}
</main>

<style>
  .toast {
    position: fixed;
    top: 14px;
    left: 50%;
    transform: translateX(-50%);
    background: #0f172a;
    color: #ffffff;
    padding: 9px 16px;
    border-radius: 999px;
    font-size: 13px;
    font-weight: 600;
    z-index: 100;
    box-shadow: 0 4px 14px rgba(15, 23, 42, 0.25);
  }
  .center-card {
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 20px;
    padding: 28px 20px;
    margin-top: 32px;
    text-align: center;
  }
  .brand {
    font-size: 24px;
    font-weight: 800;
    letter-spacing: -0.02em;
  }
  .slogan {
    font-size: 13px;
    font-weight: 600;
    color: var(--accent, #1d9bf0);
    margin-bottom: 16px;
  }
  .muted {
    color: var(--muted, #64748b);
    font-size: 14px;
  }
  .err-box {
    font-size: 13px;
    color: #475569;
    line-height: 1.45;
    margin-bottom: 16px;
  }
  .dev-login {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
</style>
