<script lang="ts">
  interface Props {
    checked: boolean;
    disabled?: boolean;
    onchange?: (next: boolean) => void;
    label?: string;
  }

  let { checked, disabled = false, onchange, label = 'Toggle' }: Props = $props();

  function handleClick(e: MouseEvent) {
    e.stopPropagation();
    if (disabled) return;
    onchange?.(!checked);
  }
</script>

<button
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  class="toggle"
  class:on={checked}
  {disabled}
  onclick={handleClick}
>
  <span class="knob"></span>
</button>

<style>
  .toggle {
    position: relative;
    width: 48px;
    height: 28px;
    border-radius: 999px;
    border: none;
    background: #cbd5e1;
    padding: 3px;
    cursor: pointer;
    transition: background 0.18s ease;
    flex-shrink: 0;
  }
  .toggle.on {
    background: var(--accent, #1d9bf0);
  }
  .toggle:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }
  .knob {
    display: block;
    width: 22px;
    height: 22px;
    border-radius: 50%;
    background: #ffffff;
    box-shadow: 0 1px 3px rgba(15, 23, 42, 0.22);
    transform: translateX(0);
    transition: transform 0.18s ease;
  }
  .toggle.on .knob {
    transform: translateX(20px);
  }
</style>
