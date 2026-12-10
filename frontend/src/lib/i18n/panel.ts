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

export const panelSessionSnippets = {
  vi: 'Các lệnh đã lưu chỉ có trong lần mở bảng điều khiển này.',
  en: 'Saved commands are available for this panel session.',
  zh: '保存的命令仅在本次面板会话中可用。',
  es: 'Los comandos guardados están disponibles durante esta sesión del panel.',
  de: 'Gespeicherte Befehle sind für diese Panel-Sitzung verfügbar.',
  ko: '저장한 명령은 현재 패널 세션에서 사용할 수 있습니다.',
  fr: 'Les commandes enregistrées sont disponibles pendant cette session du panneau.',
  ar: 'الأوامر المحفوظة متاحة خلال جلسة اللوحة الحالية.',
  pt: 'Os comandos salvos ficam disponíveis durante esta sessão do painel.',
} satisfies Record<Lang, string>

export const panelSudoUnavailable = {
  vi: 'Bảng điều khiển chưa hỗ trợ thao tác tệp với quyền quản trị.',
  en: 'Elevated file operations require an action from the host application.',
  zh: '特权文件操作需要宿主应用提供相应操作。',
  es: 'Las operaciones de archivo con privilegios requieren una acción de la aplicación anfitriona.',
  de: 'Dateioperationen mit erhöhten Rechten benötigen eine Aktion der Hostanwendung.',
  ko: '관리자 권한 파일 작업에는 호스트 애플리케이션의 동작이 필요합니다.',
  fr: 'Les opérations sur les fichiers avec privilèges nécessitent une action de l’application hôte.',
  ar: 'تتطلب عمليات الملفات ذات الصلاحيات المرتفعة إجراءً من التطبيق المضيف.',
  pt: 'Operações de arquivo elevadas exigem uma ação do aplicativo hospedeiro.',
} satisfies Record<Lang, string>

export const panelTransferUnavailable = {
  vi: 'Truyền tệp cần bộ chọn tệp của ứng dụng chủ.',
  en: 'File transfers require the host application’s file picker.',
  zh: '文件传输需要宿主应用的文件选择器。',
  es: 'Las transferencias necesitan el selector de archivos de la aplicación anfitriona.',
  de: 'Dateiübertragungen benötigen die Dateiauswahl der Hostanwendung.',
  ko: '파일을 전송하려면 호스트 애플리케이션의 파일 선택기가 필요합니다.',
  fr: 'Les transferts nécessitent le sélecteur de fichiers de l’application hôte.',
  ar: 'تتطلب عمليات نقل الملفات منتقي الملفات في التطبيق المضيف.',
  pt: 'As transferências exigem o seletor de arquivos do aplicativo hospedeiro.',
} satisfies Record<Lang, string>

export const panelFilesUnavailable = {
  vi: 'Máy chủ chưa cung cấp thao tác này cho bảng điều khiển.',
  en: 'The host bridge does not offer this file action.',
  zh: '宿主桥接器未提供此文件操作。',
  es: 'El puente del anfitrión no ofrece esta acción de archivo.',
  de: 'Die Hostschnittstelle bietet diese Dateiaktion nicht an.',
  ko: '호스트 브리지에서 이 파일 작업을 지원하지 않습니다.',
  fr: 'La passerelle de l’hôte ne propose pas cette action sur les fichiers.',
  ar: 'لا يوفر جسر المضيف هذا الإجراء على الملفات.',
  pt: 'A ponte do hospedeiro não oferece esta ação de arquivo.',
} satisfies Record<Lang, string>
