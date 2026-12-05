import { writable } from 'svelte/store';
import type { Reminder, ScheduleConfig, User } from '../api/client';

export type Screen = 'reminders' | 'editor' | 'history' | 'settings';

export const currentUser = writable<User | null>(null);
export const remindersList = writable<Reminder[]>([]);
export const currentScreen = writable<Screen>('reminders');
export const editingReminder = writable<Reminder | null>(null);
export const toastMessage = writable<string>('');

let toastTimer: ReturnType<typeof setTimeout> | null = null;
export function showToast(msg: string): void {
  toastMessage.set(msg);
  if (toastTimer) clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toastMessage.set(''), 2800);
}

const WEEKDAY_RU = ['', 'Пн', 'Вт', 'Ср', 'Чт', 'Пт', 'Сб', 'Вс'];
const WEEKDAY_EN = ['', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];

const MONTH_RU = [
  '',
  'янв',
  'фев',
  'мар',
  'апр',
  'мая',
  'июн',
  'июл',
  'авг',
  'сен',
  'окт',
  'ноя',
  'дек'
];

export function summarizeSchedule(cfg: ScheduleConfig, lang: 'ru' | 'en' = 'ru'): string {
  const isEn = lang === 'en';
  switch (cfg.type) {
    case 'once':
      return isEn ? 'One-time' : 'Разово';
    case 'interval': {
      const n = cfg.every || 1;
      if (cfg.unit === 'minutes') {
        return isEn ? `Every ${n} min` : `Каждые ${n} мин`;
      }
      if (n === 1) return isEn ? 'Every hour' : 'Каждый час';
      return isEn ? `Every ${n} hours` : `Каждые ${n} ч.`;
    }
    case 'daily': {
      const times = cfg.times || [];
      const iv = cfg.interval || 1;
      if (iv === 1) {
        if (times.length <= 1) return isEn ? `Every day · ${times[0] || ''}` : `Каждый день · ${times[0] || ''}`;
        return isEn ? `${times.length}x a day (${times.join(', ')})` : `${times.length} раза в день (${times.join(', ')})`;
      }
      return isEn ? `Every ${iv} days` : `Раз в ${iv} дн.`;
    }
    case 'weekdays':
      return isEn ? `Mon–Fri · ${(cfg.times || []).join(', ')}` : `Пн–Пт · ${(cfg.times || []).join(', ')}`;
    case 'weekends':
      return isEn ? `Sat–Sun · ${(cfg.times || []).join(', ')}` : `Сб–Вс · ${(cfg.times || []).join(', ')}`;
    case 'weekly': {
      const names = (cfg.weekdays || []).map((d) => (isEn ? WEEKDAY_EN[d] : WEEKDAY_RU[d])).join(', ');
      const iv = cfg.interval || 1;
      if (iv === 1) return names;
      return isEn ? `Every ${iv} wks · ${names}` : `Раз в ${iv} нед. · ${names}`;
    }
    case 'monthly': {
      const days = (cfg.days || []).join(', ');
      const iv = cfg.interval || 1;
      if (iv === 1) return isEn ? `Monthly on ${days}` : `Каждый месяц: ${days} числа`;
      return isEn ? `Every ${iv} mo (${days})` : `Раз в ${iv} мес. (${days} числа)`;
    }
    case 'yearly': {
      const dates = (cfg.dates || [])
        .map((d) => (isEn ? `${d.day}/${d.month}` : `${d.day} ${MONTH_RU[d.month]}`))
        .join(', ');
      const iv = cfg.interval || 1;
      if (iv === 1) return isEn ? `Yearly: ${dates}` : `Ежегодно: ${dates}`;
      return isEn ? `Every ${iv} yrs: ${dates}` : `Раз в ${iv} г.: ${dates}`;
    }
    default:
      return cfg.type;
  }
}

export function formatNextRun(unixSec: number | null, tz: string, enabled: boolean, lang: 'ru' | 'en' = 'ru'): string {
  if (!enabled || !unixSec) {
    return lang === 'en' ? 'Paused' : 'На паузе';
  }
  return formatTimestamp(unixSec, tz, lang);
}

export function formatTimestamp(unixSec: number, tz: string, lang: 'ru' | 'en' = 'ru'): string {
  try {
    const d = new Date(unixSec * 1000);
    const now = new Date();
    const locale = lang === 'en' ? 'en-US' : 'ru-RU';

    const dayFmt = new Intl.DateTimeFormat('en-CA', {
      timeZone: tz || 'UTC',
      year: 'numeric',
      month: '2-digit',
      day: '2-digit'
    });
    const dKey = dayFmt.format(d);
    const todayKey = dayFmt.format(now);
    const tomorrowKey = dayFmt.format(new Date(now.getTime() + 86400000));

    const timeStr = new Intl.DateTimeFormat(locale, {
      timeZone: tz || 'UTC',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    }).format(d);

    if (dKey === todayKey) {
      return lang === 'en' ? `Today, ${timeStr}` : `Сегодня, ${timeStr}`;
    }
    if (dKey === tomorrowKey) {
      return lang === 'en' ? `Tomorrow, ${timeStr}` : `Завтра, ${timeStr}`;
    }

    const dateStr = new Intl.DateTimeFormat(locale, {
      timeZone: tz || 'UTC',
      day: 'numeric',
      month: 'short',
      ...(d.getUTCFullYear() !== now.getUTCFullYear() ? { year: 'numeric' } : {})
    }).format(d);

    return `${dateStr}, ${timeStr}`;
  } catch {
    return new Date(unixSec * 1000).toLocaleString();
  }
}
