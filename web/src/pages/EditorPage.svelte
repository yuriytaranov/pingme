<script lang="ts">
  import { untrack } from 'svelte';
  import { api, type MonthDay, type Reminder, type ScheduleConfig, type User } from '../api/client';
  import { formatTimestamp, showToast } from '../stores/state';

  interface Props {
    user: User;
    editing: Reminder | null;
    onsaved: () => Promise<void>;
    oncancel: () => void;
  }

  let { user, editing, onsaved, oncancel }: Props = $props();

  type Mode =
    | 'once'
    | 'interval_minutes'
    | 'interval_hours'
    | 'daily_times'
    | 'daily_every'
    | 'weekly'
    | 'weekdays'
    | 'weekends'
    | 'monthly'
    | 'yearly';

  const lang = $derived(user.language || 'ru');

  function toLocalInputValue(unixSec: number, tz: string): string {
    try {
      const d = new Date(unixSec * 1000);
      const parts = new Intl.DateTimeFormat('sv-SE', {
        timeZone: tz || 'UTC',
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false
      }).formatToParts(d);
      const map: Record<string, string> = {};
      for (const p of parts) map[p.type] = p.value;
      return `${map.year}-${map.month}-${map.day}T${map.hour}:${map.minute}`;
    } catch {
      return new Date(unixSec * 1000).toISOString().slice(0, 16);
    }
  }

  function detectInitialMode(rem: Reminder | null): Mode {
    if (!rem) return 'daily_times';
    const c = rem.schedule_config;
    switch (c.type) {
      case 'once':
        return 'once';
      case 'interval':
        return c.unit === 'minutes' ? 'interval_minutes' : 'interval_hours';
      case 'daily':
        return (c.interval || 1) > 1 ? 'daily_every' : 'daily_times';
      case 'weekdays':
        return 'weekdays';
      case 'weekends':
        return 'weekends';
      case 'weekly':
        return 'weekly';
      case 'monthly':
        return 'monthly';
      case 'yearly':
        return 'yearly';
      default:
        return 'daily_times';
    }
  }

  const initRem = untrack(() => editing);
  const initMode = detectInitialMode(initRem);
  const initTZ = untrack(() => initRem?.timezone || user.timezone || 'UTC');
  const defaultOnce = toLocalInputValue(Math.floor(Date.now() / 1000) + 3600, initTZ);

  let title = $state(initRem?.title || '');
  let description = $state(initRem?.description || '');
  let mode = $state<Mode>(initMode);
  let timezone = $state(initTZ);

  // Schedule fields
  let onceDateTime = $state(
    initRem?.schedule_config.type === 'once' && initRem.schedule_config.datetime
      ? toLocalInputValue(Math.floor(new Date(initRem.schedule_config.datetime).getTime() / 1000), initTZ)
      : defaultOnce
  );
  let every = $state(initRem?.schedule_config.every || (initMode === 'interval_minutes' ? 30 : 2));
  let interval = $state(initRem?.schedule_config.interval || 1);
  let useWindow = $state(Boolean(initRem?.schedule_config.active_from && initRem?.schedule_config.active_to));
  let activeFrom = $state(initRem?.schedule_config.active_from || '09:00');
  let activeTo = $state(initRem?.schedule_config.active_to || '22:00');
  let dailyUniform = $state(Boolean(initRem?.schedule_config.count && initRem.schedule_config.count > 0));
  let dailyCount = $state(initRem?.schedule_config.count || initRem?.schedule_config.times?.length || 3);
  let times = $state<string[]>(
    initRem?.schedule_config.times?.length ? [...initRem.schedule_config.times] : ['09:00', '13:00', '19:00']
  );
  let weekdays = $state<number[]>(
    initRem?.schedule_config.weekdays?.length ? [...initRem.schedule_config.weekdays] : [1, 3, 5]
  );
  let monthDays = $state<number[]>(
    initRem?.schedule_config.days?.length ? [...initRem.schedule_config.days] : [1, 15]
  );
  let yearDates = $state<MonthDay[]>(
    initRem?.schedule_config.dates?.length
      ? initRem.schedule_config.dates.map((d) => ({ ...d }))
      : [
          { month: 1, day: 1 },
          { month: 7, day: 1 }
        ]
  );
  let overflowPolicy = $state<'clamp' | 'skip'>(initRem?.schedule_config.overflow_policy || 'clamp');

  // Optional limits
  let hasStartAt = $state(Boolean(initRem && initRem.schedule_type !== 'once'));
  let startAtInput = $state(
    toLocalInputValue(initRem?.start_at || Math.floor(Date.now() / 1000), initTZ)
  );
  let hasEndAt = $state(Boolean(initRem?.end_at));
  let endAtInput = $state(
    toLocalInputValue(initRem?.end_at || Math.floor(Date.now() / 1000) + 30 * 86400, initTZ)
  );
  let hasMaxRuns = $state(Boolean(initRem?.max_runs));
  let maxRuns = $state(initRem?.max_runs || 10);
  let enabled = $state(initRem ? initRem.enabled : true);

  let previewTimes = $state<number[]>([]);
  let previewError = $state('');
  let saving = $state(false);
  let testingSend = $state(false);

  const weekdayLabels = $derived(
    lang === 'en'
      ? [
          { id: 1, label: 'Mon' },
          { id: 2, label: 'Tue' },
          { id: 3, label: 'Wed' },
          { id: 4, label: 'Thu' },
          { id: 5, label: 'Fri' },
          { id: 6, label: 'Sat' },
          { id: 7, label: 'Sun' }
        ]
      : [
          { id: 1, label: 'Пн' },
          { id: 2, label: 'Вт' },
          { id: 3, label: 'Ср' },
          { id: 4, label: 'Чт' },
          { id: 5, label: 'Пт' },
          { id: 6, label: 'Сб' },
          { id: 7, label: 'Вс' }
        ]
  );

  function localDateTimeToRFC3339(localVal: string): string {
    // Parse YYYY-MM-DDTHH:MM in browser/selected context; construct ISO with offset
    const d = new Date(localVal);
    if (Number.isNaN(d.getTime())) return new Date().toISOString();
    return d.toISOString();
  }

  function buildScheduleConfig(): ScheduleConfig {
    const singleTime = [times[0] || '09:00'];
    switch (mode) {
      case 'once':
        return {
          type: 'once',
          datetime: localDateTimeToRFC3339(onceDateTime)
        };
      case 'interval_minutes':
        return {
          type: 'interval',
          every: Math.max(1, every),
          unit: 'minutes',
          ...(useWindow ? { active_from: activeFrom, active_to: activeTo } : {})
        };
      case 'interval_hours':
        return {
          type: 'interval',
          every: Math.max(1, every),
          unit: 'hours',
          ...(useWindow ? { active_from: activeFrom, active_to: activeTo } : {})
        };
      case 'daily_times':
        if (dailyUniform) {
          return {
            type: 'daily',
            interval: 1,
            count: Math.max(1, dailyCount),
            active_from: activeFrom,
            active_to: activeTo
          };
        }
        return {
          type: 'daily',
          interval: 1,
          times: times.slice(0, Math.max(1, dailyCount))
        };
      case 'daily_every':
        return {
          type: 'daily',
          interval: Math.max(1, interval),
          times: singleTime
        };
      case 'weekdays':
        return {
          type: 'weekdays',
          times: times.length ? times : singleTime
        };
      case 'weekends':
        return {
          type: 'weekends',
          times: times.length ? times : singleTime
        };
      case 'weekly':
        return {
          type: 'weekly',
          interval: Math.max(1, interval),
          weekdays: weekdays.length ? weekdays : [1],
          times: times.length ? times : singleTime
        };
      case 'monthly':
        return {
          type: 'monthly',
          interval: Math.max(1, interval),
          days: monthDays.length ? monthDays : [1],
          times: times.length ? times : singleTime,
          overflow_policy: overflowPolicy
        };
      case 'yearly':
        return {
          type: 'yearly',
          interval: Math.max(1, interval),
          dates: yearDates.length ? yearDates : [{ month: 1, day: 1 }],
          times: times.length ? times : singleTime,
          overflow_policy: overflowPolicy
        };
    }
  }

  function adjustDailyCount(delta: number) {
    const next = Math.min(12, Math.max(1, dailyCount + delta));
    dailyCount = next;
    while (times.length < next) {
      const h = (9 + times.length * 4) % 24;
      times.push(`${String(h).padStart(2, '0')}:00`);
    }
    if (times.length > next) {
      times = times.slice(0, next);
    }
  }

  function toggleWeekday(wd: number) {
    if (weekdays.includes(wd)) {
      if (weekdays.length > 1) weekdays = weekdays.filter((x) => x !== wd);
    } else {
      weekdays = [...weekdays, wd].sort((a, b) => a - b);
    }
  }

  function toggleMonthDay(day: number) {
    if (monthDays.includes(day)) {
      if (monthDays.length > 1) monthDays = monthDays.filter((x) => x !== day);
    } else {
      monthDays = [...monthDays, day].sort((a, b) => a - b);
    }
  }

  function addTimeSlot() {
    if (times.length >= 12) return;
    times = [...times, '12:00'];
    dailyCount = times.length;
  }

  function removeTimeSlot(idx: number) {
    if (times.length <= 1) return;
    times = times.filter((_, i) => i !== idx);
    dailyCount = times.length;
  }

  function addYearDate() {
    yearDates = [...yearDates, { month: 1, day: 1 }];
  }

  function removeYearDate(idx: number) {
    if (yearDates.length <= 1) return;
    yearDates = yearDates.filter((_, i) => i !== idx);
  }

  // Reactive schedule preview (next 5 runs)
  $effect(() => {
    const cfg = buildScheduleConfig();
    const tz = timezone;
    const sAt = hasStartAt ? Math.floor(new Date(startAtInput).getTime() / 1000) : undefined;
    const eAt = hasEndAt ? Math.floor(new Date(endAtInput).getTime() / 1000) : null;
    const mRuns = hasMaxRuns ? maxRuns : null;

    const timer = setTimeout(async () => {
      try {
        previewError = '';
        previewTimes = await api.previewSchedule({
          schedule_config: cfg,
          timezone: tz,
          start_at: sAt,
          end_at: eAt,
          max_runs: mRuns,
          count: 5
        });
      } catch (e) {
        previewTimes = [];
        previewError = (e as Error).message;
      }
    }, 220);

    return () => clearTimeout(timer);
  });

  async function save() {
    if (!title.trim()) {
      showToast(lang === 'en' ? 'Enter a title' : 'Введите название напоминания');
      return;
    }
    saving = true;
    try {
      const cfg = buildScheduleConfig();
      const startUnix = hasStartAt ? Math.floor(new Date(startAtInput).getTime() / 1000) : undefined;
      const endUnix = hasEndAt ? Math.floor(new Date(endAtInput).getTime() / 1000) : null;
      const runs = hasMaxRuns ? maxRuns : null;

      if (editing) {
        await api.updateReminder(editing.id, {
          title: title.trim(),
          description: description.trim(),
          schedule_config: cfg,
          timezone,
          start_at: startUnix,
          end_at: endUnix,
          clear_end_at: !hasEndAt,
          max_runs: runs,
          clear_max_runs: !hasMaxRuns,
          enabled
        });
        showToast(lang === 'en' ? 'Saved' : 'Сохранено');
      } else {
        await api.createReminder({
          title: title.trim(),
          description: description.trim(),
          schedule_config: cfg,
          timezone,
          start_at: startUnix,
          end_at: endUnix,
          max_runs: runs,
          enabled
        });
        showToast(lang === 'en' ? 'Reminder created' : 'Напоминание создано');
      }
      await onsaved();
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      saving = false;
    }
  }

  async function sendTest() {
    if (!editing) return;
    testingSend = true;
    try {
      await api.testReminder(editing.id);
      showToast(lang === 'en' ? 'Test notification queued!' : 'Тестовое уведомление отправлено!');
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      testingSend = false;
    }
  }

  async function removeReminder() {
    if (!editing) return;
    const msg = lang === 'en' ? 'Delete this reminder?' : 'Удалить напоминание? История сохранится.';
    if (!confirm(msg)) return;
    saving = true;
    try {
      await api.deleteReminder(editing.id);
      showToast(lang === 'en' ? 'Deleted' : 'Удалено');
      await onsaved();
    } catch (e) {
      showToast((e as Error).message);
    } finally {
      saving = false;
    }
  }
</script>

<div class="editor-screen">
  <header class="editor-top">
    <button type="button" class="close-btn" onclick={oncancel} aria-label="Back">✕</button>
    <h1>
      {editing
        ? lang === 'en'
          ? 'Edit Reminder'
          : 'Редактирование'
        : lang === 'en'
          ? 'New Reminder'
          : 'Создание'}
    </h1>
    <div style="width: 32px"></div>
  </header>

  <div class="form-group">
    <label for="rem-title">{lang === 'en' ? 'Title' : 'Название'}</label>
    <input
      id="rem-title"
      type="text"
      class="field"
      placeholder={lang === 'en' ? 'Drink water' : 'Выпить воды'}
      bind:value={title}
      maxlength="200"
    />
  </div>

  <div class="form-group">
    <label for="rem-desc">{lang === 'en' ? 'Description' : 'Описание'}</label>
    <textarea
      id="rem-desc"
      class="field"
      rows="2"
      placeholder={lang === 'en' ? 'A glass of water' : 'Стакан воды'}
      bind:value={description}
      maxlength="2000"
    ></textarea>
  </div>

  <div class="form-group">
    <label for="rem-mode">{lang === 'en' ? 'Repeat' : 'Повторение'}</label>
    <select id="rem-mode" class="field" bind:value={mode}>
      <option value="daily_times">{lang === 'en' ? 'N times a day' : 'N раз в день'}</option>
      <option value="daily_every">{lang === 'en' ? 'Every N days' : 'Каждые N дней'}</option>
      <option value="interval_minutes">{lang === 'en' ? 'Every N minutes' : 'Каждые N минут'}</option>
      <option value="interval_hours">{lang === 'en' ? 'Every N hours' : 'Каждые N часов'}</option>
      <option value="weekly">{lang === 'en' ? 'Weekly / Every N weeks' : 'По дням недели / Каждые N недель'}</option>
      <option value="weekdays">{lang === 'en' ? 'Workdays (Mon–Fri)' : 'Рабочие дни (Пн–Пт)'}</option>
      <option value="weekends">{lang === 'en' ? 'Weekends (Sat–Sun)' : 'Выходные (Сб–Вс)'}</option>
      <option value="monthly">{lang === 'en' ? 'Monthly / Every N months' : 'По числам месяца / Каждые N месяцев'}</option>
      <option value="yearly">{lang === 'en' ? 'Yearly / Every N years' : 'По датам года / Каждые N лет'}</option>
      <option value="once">{lang === 'en' ? 'One-time' : 'Разово'}</option>
    </select>
  </div>

  {#if mode === 'once'}
    <div class="form-group">
      <label for="once-dt">{lang === 'en' ? 'Date & Time' : 'Дата и время'}</label>
      <input id="once-dt" type="datetime-local" class="field" bind:value={onceDateTime} />
    </div>
  {/if}

  {#if mode === 'interval_minutes' || mode === 'interval_hours'}
    <div class="form-group">
      <span class="label-text">
        {mode === 'interval_minutes'
          ? lang === 'en'
            ? 'Every (minutes)'
            : 'Интервал (минут)'
          : lang === 'en'
            ? 'Every (hours)'
            : 'Интервал (часов)'}
      </span>
      <div class="stepper">
        <button type="button" onclick={() => (every = Math.max(1, every - (mode === 'interval_minutes' ? 5 : 1)))}>−</button>
        <input type="number" min="1" class="stepper-num" bind:value={every} />
        <button type="button" onclick={() => (every = every + (mode === 'interval_minutes' ? 5 : 1))}>+</button>
      </div>
    </div>

    <div class="form-group">
      <label class="inline-check">
        <input type="checkbox" bind:checked={useWindow} />
        <span>{lang === 'en' ? 'Active hours window' : 'Ограничить временным диапазоном'}</span>
      </label>
      {#if useWindow}
        <div class="row-2">
          <input type="time" class="field" bind:value={activeFrom} />
          <input type="time" class="field" bind:value={activeTo} />
        </div>
      {/if}
    </div>
  {/if}

  {#if mode === 'daily_times'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Count per day' : 'Количество в день'}</span>
      <div class="stepper">
        <button type="button" onclick={() => adjustDailyCount(-1)}>−</button>
        <span>{dailyCount}</span>
        <button type="button" onclick={() => adjustDailyCount(1)}>+</button>
      </div>
    </div>

    <div class="form-group">
      <label class="inline-check">
        <input type="checkbox" bind:checked={dailyUniform} />
        <span>{lang === 'en' ? 'Distribute evenly in range' : 'Распределить равномерно в диапазоне'}</span>
      </label>
    </div>

    {#if dailyUniform}
      <div class="form-group">
        <span class="label-text">{lang === 'en' ? 'Active range' : 'Диапазон времени'}</span>
        <div class="row-2">
          <input type="time" class="field" bind:value={activeFrom} />
          <input type="time" class="field" bind:value={activeTo} />
        </div>
      </div>
    {:else}
      <div class="form-group">
        <span class="label-text">{lang === 'en' ? 'Times' : 'Время'}</span>
        <div class="time-chips">
          {#each times.slice(0, dailyCount) as _, i}
            <input type="time" class="time-chip" bind:value={times[i]} />
          {/each}
        </div>
      </div>
    {/if}
  {/if}

  {#if mode === 'daily_every'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Every N days' : 'Каждые N дней'}</span>
      <div class="stepper">
        <button type="button" onclick={() => (interval = Math.max(1, interval - 1))}>−</button>
        <span>{interval}</span>
        <button type="button" onclick={() => (interval = interval + 1)}>+</button>
      </div>
    </div>
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Time' : 'Время'}</span>
      <input type="time" class="field" bind:value={times[0]} />
    </div>
  {/if}

  {#if mode === 'weekly'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Every N weeks' : 'Интервал недель'}</span>
      <div class="stepper">
        <button type="button" onclick={() => (interval = Math.max(1, interval - 1))}>−</button>
        <span>{interval}</span>
        <button type="button" onclick={() => (interval = interval + 1)}>+</button>
      </div>
    </div>
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Weekdays' : 'Дни недели'}</span>
      <div class="weekday-grid">
        {#each weekdayLabels as wd}
          <button
            type="button"
            class="day-pill"
            class:on={weekdays.includes(wd.id)}
            onclick={() => toggleWeekday(wd.id)}
          >
            {wd.label}
          </button>
        {/each}
      </div>
    </div>
  {/if}

  {#if mode === 'monthly'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Every N months' : 'Интервал месяцев'}</span>
      <div class="stepper">
        <button type="button" onclick={() => (interval = Math.max(1, interval - 1))}>−</button>
        <span>{interval}</span>
        <button type="button" onclick={() => (interval = interval + 1)}>+</button>
      </div>
    </div>
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Days of month' : 'Числа месяца'}</span>
      <div class="month-grid">
        {#each Array.from({ length: 31 }, (_, i) => i + 1) as d}
          <button
            type="button"
            class="num-pill"
            class:on={monthDays.includes(d)}
            onclick={() => toggleMonthDay(d)}
          >
            {d}
          </button>
        {/each}
      </div>
    </div>
    <div class="form-group">
      <label for="ovf-m">{lang === 'en' ? 'Short months (29–31)' : 'Короткие месяцы (29–31 число)'}</label>
      <select id="ovf-m" class="field" bind:value={overflowPolicy}>
        <option value="clamp">{lang === 'en' ? 'Move to last day of month' : 'Переносить на последний день месяца'}</option>
        <option value="skip">{lang === 'en' ? 'Skip short months' : 'Пропускать месяц'}</option>
      </select>
    </div>
  {/if}

  {#if mode === 'yearly'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Every N years' : 'Интервал лет'}</span>
      <div class="stepper">
        <button type="button" onclick={() => (interval = Math.max(1, interval - 1))}>−</button>
        <span>{interval}</span>
        <button type="button" onclick={() => (interval = interval + 1)}>+</button>
      </div>
    </div>
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Dates (Month / Day)' : 'Даты (Месяц и число)'}</span>
      {#each yearDates as yd, idx}
        <div class="year-row">
          <select class="field" bind:value={yd.month}>
            {#each Array.from({ length: 12 }, (_, i) => i + 1) as m}
              <option value={m}>{m}</option>
            {/each}
          </select>
          <input type="number" min="1" max="31" class="field" bind:value={yd.day} />
          {#if yearDates.length > 1}
            <button type="button" class="mini-del" onclick={() => removeYearDate(idx)}>✕</button>
          {/if}
        </div>
      {/each}
      <button type="button" class="ghost-btn" onclick={addYearDate}>
        + {lang === 'en' ? 'Add date' : 'Добавить дату'}
      </button>
    </div>
    <div class="form-group">
      <label for="ovf-y">{lang === 'en' ? 'Feb 29 in non-leap years' : '29 февраля в невисокосный год'}</label>
      <select id="ovf-y" class="field" bind:value={overflowPolicy}>
        <option value="clamp">{lang === 'en' ? 'Run on Feb 28' : 'Переносить на 28 февраля'}</option>
        <option value="skip">{lang === 'en' ? 'Leap years only' : 'Только в високосные годы'}</option>
      </select>
    </div>
  {/if}

  {#if mode === 'weekly' || mode === 'weekdays' || mode === 'weekends' || mode === 'monthly' || mode === 'yearly'}
    <div class="form-group">
      <span class="label-text">{lang === 'en' ? 'Time of day' : 'Время срабатывания'}</span>
      <div class="time-chips">
        {#each times as _, idx}
          <div class="chip-with-del">
            <input type="time" class="time-chip" bind:value={times[idx]} />
            {#if times.length > 1}
              <button type="button" class="chip-del" onclick={() => removeTimeSlot(idx)}>✕</button>
            {/if}
          </div>
        {/each}
        <button type="button" class="ghost-chip" onclick={addTimeSlot}>+</button>
      </div>
    </div>
  {/if}

  {#if mode !== 'once'}
    <details class="advanced-box" open={hasEndAt || hasMaxRuns || hasStartAt}>
      <summary>{lang === 'en' ? 'Limits & Timezone' : 'Границы, дата окончания и часовой пояс'}</summary>
      <div class="adv-body">
        <label class="inline-check">
          <input type="checkbox" bind:checked={hasStartAt} />
          <span>{lang === 'en' ? 'Custom start date' : 'Задать дату начала'}</span>
        </label>
        {#if hasStartAt}
          <input type="datetime-local" class="field" bind:value={startAtInput} />
        {/if}

        <label class="inline-check">
          <input type="checkbox" bind:checked={hasEndAt} />
          <span>{lang === 'en' ? 'End date' : 'Дата окончания (иначе без ограничений)'}</span>
        </label>
        {#if hasEndAt}
          <input type="datetime-local" class="field" bind:value={endAtInput} />
        {/if}

        <label class="inline-check">
          <input type="checkbox" bind:checked={hasMaxRuns} />
          <span>{lang === 'en' ? 'Max occurrences' : 'Максимум повторений'}</span>
        </label>
        {#if hasMaxRuns}
          <input type="number" min="1" class="field" bind:value={maxRuns} />
        {/if}

        <div class="form-group" style="margin-top: 8px">
          <label for="rem-tz">{lang === 'en' ? 'Timezone (IANA)' : 'Часовой пояс'}</label>
          <input id="rem-tz" type="text" class="field" bind:value={timezone} />
        </div>
      </div>
    </details>
  {/if}

  <section class="preview-card">
    <div class="preview-title">
      {lang === 'en' ? 'Next 5 occurrences' : 'Следующие срабатывания (предпросмотр)'}
    </div>
    {#if previewError}
      <div class="preview-err">{previewError}</div>
    {:else if previewTimes.length === 0}
      <div class="preview-muted">{lang === 'en' ? 'No upcoming runs' : 'Нет предстоящих срабатываний'}</div>
    {:else}
      <ul class="preview-list">
        {#each previewTimes as ts, i}
          <li>
            <span class="idx">{i + 1}.</span>
            <span>{formatTimestamp(ts, timezone, lang)}</span>
          </li>
        {/each}
      </ul>
    {/if}
  </section>

  <div class="actions-stack">
    <button type="button" class="primary-btn" disabled={saving} onclick={save}>
      {saving ? '…' : lang === 'en' ? 'Save' : 'Сохранить'}
    </button>

    {#if editing}
      <div class="row-2">
        <button type="button" class="secondary-btn" disabled={testingSend} onclick={sendTest}>
          🔔 {lang === 'en' ? 'Test in Bot' : 'Тест в бот'}
        </button>
        <button type="button" class="danger-btn" disabled={saving} onclick={removeReminder}>
          🗑️ {lang === 'en' ? 'Delete' : 'Удалить'}
        </button>
      </div>
    {/if}
  </div>
</div>

<style>
  .editor-screen {
    padding-bottom: 40px;
  }
  .editor-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 16px;
  }
  .editor-top h1 {
    font-size: 20px;
    font-weight: 700;
    margin: 0;
  }
  .close-btn {
    width: 32px;
    height: 32px;
    border-radius: 50%;
    border: none;
    background: #e2e8f0;
    color: #334155;
    font-size: 15px;
    cursor: pointer;
  }
  .form-group {
    margin-bottom: 14px;
  }
  label,
  .label-text {
    display: block;
    font-size: 13px;
    font-weight: 600;
    color: var(--muted, #64748b);
    margin-bottom: 6px;
  }
  .inline-check {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
    color: var(--text, #0f172a);
    cursor: pointer;
    margin-bottom: 6px;
  }
  .stepper {
    display: flex;
    align-items: center;
    justify-content: space-between;
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 14px;
    padding: 6px 12px;
  }
  .stepper button {
    width: 36px;
    height: 36px;
    border: none;
    border-radius: 10px;
    background: #f1f5f9;
    font-size: 20px;
    color: #0f172a;
    cursor: pointer;
  }
  .stepper span {
    font-size: 16px;
    font-weight: 700;
  }
  .stepper-num {
    width: 80px;
    text-align: center;
    border: none;
    font-size: 16px;
    font-weight: 700;
    background: transparent;
    color: inherit;
  }
  .row-2 {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 10px;
  }
  .time-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .time-chip {
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 12px;
    padding: 9px 11px;
    font-size: 15px;
    font-weight: 600;
    color: inherit;
  }
  .chip-with-del {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .chip-del,
  .mini-del {
    border: none;
    background: #fee2e2;
    color: #b91c1c;
    border-radius: 8px;
    width: 26px;
    height: 26px;
    cursor: pointer;
  }
  .ghost-chip {
    border: 1px dashed #94a3b8;
    background: transparent;
    border-radius: 12px;
    padding: 8px 14px;
    font-size: 16px;
    cursor: pointer;
    color: var(--accent, #1d9bf0);
  }
  .weekday-grid {
    display: grid;
    grid-template-columns: repeat(7, 1fr);
    gap: 6px;
  }
  .day-pill {
    border: 1px solid var(--border-color, #e2e8f0);
    background: var(--card-bg, #ffffff);
    border-radius: 10px;
    padding: 9px 0;
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
    color: var(--text, #0f172a);
  }
  .day-pill.on,
  .num-pill.on {
    background: var(--accent, #1d9bf0);
    border-color: var(--accent, #1d9bf0);
    color: #ffffff;
  }
  .month-grid {
    display: grid;
    grid-template-columns: repeat(7, 1fr);
    gap: 5px;
  }
  .num-pill {
    border: 1px solid var(--border-color, #e2e8f0);
    background: var(--card-bg, #ffffff);
    border-radius: 8px;
    padding: 7px 0;
    font-size: 12px;
    font-weight: 600;
    cursor: pointer;
    color: var(--text, #0f172a);
  }
  .year-row {
    display: grid;
    grid-template-columns: 1fr 1fr auto;
    gap: 8px;
    align-items: center;
    margin-bottom: 8px;
  }
  .ghost-btn {
    border: 1px dashed var(--accent, #1d9bf0);
    background: transparent;
    color: var(--accent, #1d9bf0);
    border-radius: 10px;
    padding: 8px 12px;
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
  }
  .advanced-box {
    background: var(--card-bg, #ffffff);
    border: 1px solid var(--border-color, #e2e8f0);
    border-radius: 14px;
    padding: 11px 14px;
    margin-bottom: 14px;
  }
  .advanced-box summary {
    font-size: 13px;
    font-weight: 600;
    cursor: pointer;
    color: #475569;
  }
  .adv-body {
    margin-top: 10px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .preview-card {
    background: #f0f9ff;
    border: 1px solid #bae6fd;
    border-radius: 14px;
    padding: 12px 14px;
    margin-bottom: 18px;
  }
  .preview-title {
    font-size: 12px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.03em;
    color: #0369a1;
    margin-bottom: 8px;
  }
  .preview-list {
    list-style: none;
    padding: 0;
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 13px;
    color: #0c4a6e;
  }
  .preview-list .idx {
    color: #0284c7;
    font-weight: 600;
    margin-right: 6px;
  }
  .preview-err {
    font-size: 13px;
    color: #b91c1c;
  }
  .preview-muted {
    font-size: 13px;
    color: #64748b;
  }
  .actions-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .secondary-btn {
    border: 1px solid var(--border-color, #cbd5e1);
    background: var(--card-bg, #ffffff);
    color: var(--text, #0f172a);
    border-radius: 14px;
    padding: 12px;
    font-size: 14px;
    font-weight: 600;
    cursor: pointer;
  }
  .danger-btn {
    border: 1px solid #fecaca;
    background: #fef2f2;
    color: #b91c1c;
    border-radius: 14px;
    padding: 12px;
    font-size: 14px;
    font-weight: 600;
    cursor: pointer;
  }
</style>
