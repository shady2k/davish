import type { Lang } from './index'

// The panel's launcher can bind to a machine without a running systemd.
export const systemdUnavailable = {
  vi: 'Không có systemd trên máy này.',
  en: 'systemd is unavailable on this host.',
  zh: '此主机的 systemd 不可用。',
  es: 'systemd no está disponible en este equipo.',
  de: 'systemd ist auf diesem Host nicht verfügbar.',
  ko: '이 호스트에서는 systemd를 사용할 수 없습니다.',
  fr: 'systemd est indisponible sur cet hôte.',
  ar: 'خدمة systemd غير متاحة على هذا المضيف.',
  pt: 'O systemd não está disponível neste host.',
} satisfies Record<Lang, string>
