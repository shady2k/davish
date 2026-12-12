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

// A typed reason of a monitor status: the applet shows these instead of the
// Go text, which is the log's.
export const transportUnsupported = {
  vi: 'Bảng điều khiển không đọc được số liệu từ máy chủ này.',
  en: 'The panel cannot collect readings from this host.',
  zh: '面板无法从此主机读取监控数据。',
  es: 'El panel no puede leer las métricas de este equipo.',
  de: 'Das Bedienfeld kann von diesem Host keine Messwerte lesen.',
  ko: '패널에서 이 호스트의 측정값을 읽을 수 없습니다.',
  fr: 'Le panneau ne peut pas lire les mesures de cet hôte.',
  ar: 'لا تستطيع اللوحة قراءة القياسات من هذا المضيف.',
  pt: 'O painel não consegue ler as métricas deste host.',
} satisfies Record<Lang, string>

export const transportTruncated = {
  vi: 'Kết quả đọc lớn hơn mức bảng điều khiển chuyển được.',
  en: 'The reading is larger than the panel can carry.',
  zh: '读数超出面板可传输的大小。',
  es: 'La lectura es mayor de lo que el panel puede transportar.',
  de: 'Die Messung ist größer, als das Bedienfeld übertragen kann.',
  ko: '측정값이 패널이 전달할 수 있는 크기보다 큽니다.',
  fr: 'La mesure dépasse ce que le panneau peut transporter.',
  ar: 'القراءة أكبر مما تستطيع اللوحة نقله.',
  pt: 'A leitura é maior do que o painel consegue transportar.',
} satisfies Record<Lang, string>

export const uploadSizeLimit = {
  vi: 'Tệp vượt quá giới hạn tải lên của bảng điều khiển.',
  en: 'The file exceeds the panel upload size limit.',
  zh: '文件超出面板的上传大小限制。',
  es: 'El archivo supera el límite de tamaño de carga del panel.',
  de: 'Die Datei überschreitet die Upload-Größenbeschränkung des Bedienfelds.',
  ko: '파일이 패널의 업로드 크기 제한을 초과했습니다.',
  fr: 'Le fichier dépasse la taille maximale de téléversement du panneau.',
  ar: 'يتجاوز الملف الحد الأقصى لحجم الرفع في اللوحة.',
  pt: 'O arquivo excede o limite de tamanho de envio do painel.',
} satisfies Record<Lang, string>
