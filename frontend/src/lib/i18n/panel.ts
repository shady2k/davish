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

export const terminalActionUnavailable = {
  vi: 'Thao tác này cần cửa sổ dòng lệnh và không có trong bảng điều khiển.',
  en: 'This action requires a terminal and is unavailable in the panel.',
  zh: '此操作需要终端，无法在面板中使用。',
  es: 'Esta acción requiere un terminal y no está disponible en el panel.',
  de: 'Diese Aktion benötigt ein Terminal und ist im Bedienfeld nicht verfügbar.',
  ko: '이 작업에는 터미널이 필요하며 패널에서는 사용할 수 없습니다.',
  fr: 'Cette action nécessite un terminal et est indisponible dans le panneau.',
  ar: 'يتطلب هذا الإجراء طرفية ولا يتوفر في اللوحة.',
  pt: 'Esta ação requer um terminal e não está disponível no painel.',
} satisfies Record<Lang, string>

export const ollamaUnavailable = {
  vi: 'Bảng điều khiển không cung cấp kết nối HTTP đến Ollama trên máy này.',
  en: 'The panel has no HTTP connection to Ollama on this host.',
  zh: '面板无法通过 HTTP 连接此主机上的 Ollama。',
  es: 'El panel no permite conectarse a Ollama por HTTP en este equipo.',
  de: 'Das Bedienfeld bietet keine HTTP-Verbindung zu Ollama auf diesem Host.',
  ko: '패널에서는 이 호스트의 Ollama에 HTTP로 연결할 수 없습니다.',
  fr: 'Le panneau ne fournit pas de connexion HTTP à Ollama sur cet hôte.',
  ar: 'لا توفر اللوحة اتصال HTTP بخدمة Ollama على هذا المضيف.',
  pt: 'O painel não oferece conexão HTTP ao Ollama neste host.',
} satisfies Record<Lang, string>

export const desktopActionUnavailable = {
  vi: 'Thao tác này cần ứng dụng máy tính.',
  en: 'This action requires the desktop app.',
  zh: '此操作需要桌面应用。',
  es: 'Esta acción requiere la aplicación de escritorio.',
  de: 'Diese Aktion erfordert die Desktop-App.',
  ko: '이 작업에는 데스크톱 앱이 필요합니다.',
  fr: 'Cette action nécessite l’application de bureau.',
  ar: 'يتطلب هذا الإجراء تطبيق سطح المكتب.',
  pt: 'Esta ação requer o aplicativo para desktop.',
} satisfies Record<Lang, string>
