export interface User {
  id: number;
  telegram_id: number;
  chat_id: number;
  username: string;
  first_name: string;
  timezone: string;
  language: 'ru' | 'en';
  notifications_enabled: boolean;
  snooze_minutes: number;
  silent_notifications: boolean;
  created_at: number;
  updated_at: number;
}

export interface MonthDay {
  month: number;
  day: number;
}

export interface ScheduleConfig {
  type: 'once' | 'interval' | 'daily' | 'weekly' | 'weekdays' | 'weekends' | 'monthly' | 'yearly';
  datetime?: string;
  every?: number;
  unit?: 'minutes' | 'hours';
  interval?: number;
  times?: string[];
  count?: number;
  active_from?: string;
  active_to?: string;
  weekdays?: number[];
  days?: number[];
  dates?: MonthDay[];
  overflow_policy?: 'clamp' | 'skip';
}

export interface Reminder {
  id: number;
  user_id: number;
  title: string;
  description: string;
  schedule_type: ScheduleConfig['type'];
  schedule_config: ScheduleConfig;
  timezone: string;
  start_at: number;
  end_at: number | null;
  max_runs: number | null;
  run_count: number;
  next_run_at: number | null;
  enabled: boolean;
  created_at: number;
  updated_at: number;
}

export interface ReminderEvent {
  id: number;
  reminder_id: number;
  reminder_title?: string;
  reminder_description?: string;
  chat_id: number;
  scheduled_at: number;
  sent_at: number | null;
  acknowledged_at: number | null;
  message_id: number | null;
  delete_state: 'none' | 'deleted' | 'edited' | 'retained';
  status: 'pending' | 'retry' | 'sent' | 'acknowledged' | 'missed' | 'failed';
  attempts: number;
  next_attempt_at: number;
  is_snooze: boolean;
  last_error: string | null;
  created_at: number;
}

let sessionToken = localStorage.getItem('pingme_token') || '';

export function setSessionToken(tok: string): void {
  sessionToken = tok;
  if (tok) {
    localStorage.setItem('pingme_token', tok);
  } else {
    localStorage.removeItem('pingme_token');
  }
}

export function getTelegramInitData(): string {
  const tg = (window as unknown as { Telegram?: { WebApp?: { initData?: string } } }).Telegram;
  if (tg?.WebApp?.initData) {
    return tg.WebApp.initData;
  }
  const params = new URLSearchParams(window.location.search);
  return params.get('initData') || '';
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(options.headers as Record<string, string> | undefined)
  };
  if (sessionToken) {
    headers['Authorization'] = `Bearer ${sessionToken}`;
  } else {
    const initData = getTelegramInitData();
    if (initData) {
      headers['X-Telegram-Init-Data'] = initData;
    }
  }

  const resp = await fetch(path, { ...options, headers });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    throw new Error((data as { error?: string }).error || `HTTP ${resp.status}`);
  }
  return data as T;
}

export const api = {
  async authTelegram(initData: string, timezone: string): Promise<{ token: string; user: User }> {
    const res = await request<{ token: string; user: User }>('/api/v1/auth/telegram', {
      method: 'POST',
      body: JSON.stringify({ init_data: initData, timezone })
    });
    setSessionToken(res.token);
    return res;
  },

  async listReminders(status: 'all' | 'active' | 'archived' = 'all'): Promise<Reminder[]> {
    const res = await request<{ reminders: Reminder[] }>(`/api/v1/reminders?status=${status}`);
    return res.reminders || [];
  },

  async createReminder(payload: {
    title: string;
    description: string;
    schedule_config: ScheduleConfig;
    timezone: string;
    start_at?: number;
    end_at?: number | null;
    max_runs?: number | null;
    enabled?: boolean;
  }): Promise<Reminder> {
    const res = await request<{ reminder: Reminder }>('/api/v1/reminders', {
      method: 'POST',
      body: JSON.stringify(payload)
    });
    return res.reminder;
  },

  async updateReminder(
    id: number,
    payload: {
      title?: string;
      description?: string;
      schedule_config?: ScheduleConfig;
      timezone?: string;
      start_at?: number;
      end_at?: number | null;
      clear_end_at?: boolean;
      max_runs?: number | null;
      clear_max_runs?: boolean;
      enabled?: boolean;
    }
  ): Promise<Reminder> {
    const res = await request<{ reminder: Reminder }>(`/api/v1/reminders/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload)
    });
    return res.reminder;
  },

  async deleteReminder(id: number): Promise<void> {
    await request(`/api/v1/reminders/${id}`, { method: 'DELETE' });
  },

  async enableReminder(id: number): Promise<Reminder> {
    const res = await request<{ reminder: Reminder }>(`/api/v1/reminders/${id}/enable`, { method: 'POST' });
    return res.reminder;
  },

  async disableReminder(id: number): Promise<Reminder> {
    const res = await request<{ reminder: Reminder }>(`/api/v1/reminders/${id}/disable`, { method: 'POST' });
    return res.reminder;
  },

  async testReminder(id: number): Promise<ReminderEvent> {
    const res = await request<{ event: ReminderEvent }>(`/api/v1/reminders/${id}/test`, { method: 'POST' });
    return res.event;
  },

  async previewSchedule(payload: {
    schedule_config: ScheduleConfig;
    timezone: string;
    start_at?: number;
    end_at?: number | null;
    max_runs?: number | null;
    count?: number;
  }): Promise<number[]> {
    const res = await request<{ occurrences: number[] }>('/api/v1/schedule/preview', {
      method: 'POST',
      body: JSON.stringify(payload)
    });
    return res.occurrences || [];
  },

  async listEvents(status = 'all', limit = 60): Promise<ReminderEvent[]> {
    const res = await request<{ events: ReminderEvent[] }>(
      `/api/v1/events?status=${encodeURIComponent(status)}&limit=${limit}`
    );
    return res.events || [];
  },

  async getSettings(): Promise<{ settings: User; bot_connected: boolean }> {
    return request<{ settings: User; bot_connected: boolean }>('/api/v1/settings');
  },

  async updateSettings(payload: {
    timezone?: string;
    language?: 'ru' | 'en';
    notifications_enabled?: boolean;
    snooze_minutes?: number;
    silent_notifications?: boolean;
  }): Promise<{ settings: User; bot_connected: boolean }> {
    return request<{ settings: User; bot_connected: boolean }>('/api/v1/settings', {
      method: 'PATCH',
      body: JSON.stringify(payload)
    });
  }
};
