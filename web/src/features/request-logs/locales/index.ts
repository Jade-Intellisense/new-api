import i18n from '@/i18n/config'

import en from './en.json'
import fr from './fr.json'
import ja from './ja.json'
import ru from './ru.json'
import vi from './vi.json'
import zhTW from './zh-TW.json'
import zhCN from './zh.json'

function registerRequestLogLocales() {
  for (const [language, translations] of Object.entries({
    en,
    fr,
    ja,
    ru,
    vi,
    zhCN,
    zhTW,
  })) {
    i18n.addResourceBundle(language, 'requestLogs', translations, true, true)
  }
}

if (i18n.isInitialized) registerRequestLogLocales()
i18n.on('initialized', registerRequestLogLocales)
