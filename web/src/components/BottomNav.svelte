<script lang="ts">
  import type { Screen } from '../stores/state';

  interface Props {
    active: Screen;
    lang: 'ru' | 'en';
    onselect: (screen: Screen) => void;
  }

  let { active, lang, onselect }: Props = $props();

  const items = $derived([
    { id: 'reminders' as Screen, icon: '🔔', label: lang === 'en' ? 'Reminders' : 'Напоминания' },
    { id: 'history' as Screen, icon: '📋', label: lang === 'en' ? 'History' : 'История' },
    { id: 'settings' as Screen, icon: '⚙️', label: lang === 'en' ? 'Settings' : 'Настройки' }
  ]);
</script>

<nav class="bottom-nav">
  {#each items as item}
    <button
      type="button"
      class="nav-btn"
      class:selected={active === item.id}
      onclick={() => onselect(item.id)}
    >
      <span class="nav-icon">{item.icon}</span>
      <span class="nav-label">{item.label}</span>
    </button>
  {/each}
</nav>

<style>
  .bottom-nav {
    position: fixed;
    bottom: 0;
    left: 0;
    right: 0;
    display: flex;
    justify-content: space-around;
    background: var(--card-bg, #ffffff);
    border-top: 1px solid var(--border-color, #e2e8f0);
    padding: 8px 12px calc(8px + env(safe-area-inset-bottom, 0px));
    z-index: 20;
  }
  .nav-btn {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 3px;
    background: none;
    border: none;
    color: var(--muted, #64748b);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    padding: 4px 0;
    transition: color 0.15s ease;
  }
  .nav-btn.selected {
    color: var(--accent, #1d9bf0);
    font-weight: 600;
  }
  .nav-icon {
    font-size: 17px;
    line-height: 1;
  }
</style>
