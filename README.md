# BROray-Light 3.5.13

BROray-Light — лёгкий менеджер Xray для роутеров Keenetic и Netcraze. Go-бинарник содержит WebUI с тремя страницами и использует учётные записи роутера. Xray устанавливается отдельно с Главной. В разделе «Проект и поддержка» на Главной доступны сайт, GitHub, Telegram и CloudTips.

## Обновление с Go 3.5.10

[BROray-Light 3.5.13 Stable](https://github.com/BROadmin/BROray-Light/releases/tag/v3.5.13) основан на [BROray v3.5.13-r11](docs/UPSTREAM-GO.md). Сохраняются служба, настройки и установленное ядро Xray.

1. Сохраните закрытую копию `/opt/broray-light/state` и исходные ссылки. На время перезапуска связь через прокси прервётся.
2. На Главной откройте **BROray-Light → Проверить обновление → Обновить**. Приложение проверит подпись манифеста и SHA-256 архива.
3. Снова войдите в WebUI и проверьте версию и выбранный сервер.

Для первой установки или повторной установки той же версии используйте [команду Entware](docs/INSTALL-GO.md#online) либо [локальный комплект](https://github.com/BROadmin/BROray-Light/releases/download/v3.5.13/BROray-Light-3.5.13-Entware.zip) и [инструкцию](docs/INSTALL-GO.md#3-загрузите-архив-на-роутер).

[Документация на сайте](https://docs.brovibe.cloud/broray-light/) · [Изменения](CHANGELOG.md) · [Результаты проверок](docs/VALIDATION-GO.md)

## Сборка

В корне репозитория запустите `go run -mod=vendor ./tools/light-release -out dist` с Go 1.24.13. Каталог для результата должен быть новым. При передаче параметров `-issued` и `-expires` в формате RFC3339 сборщик также создаёт неподписанный манифест. Суммы в команде Entware рассчитываются из полученных файлов.

- [Установка и ручной переход с Light 1.x/2.0](docs/INSTALL-GO.md)
- [Руководство по WebUI, серверам и подпискам](docs/USER-GUIDE-GO.md)
- [История версий](CHANGELOG.md) · [Проверки и ограничения](docs/VALIDATION-GO.md)
- [Происхождение кода](docs/UPSTREAM-GO.md) · [Лицензия](LICENSE)

После установки WebUI доступен на `http://LAN-IP:8080/`. При зарегистрированном домене роутера Light автоматически настраивает доступ через `https://brolight.ДОМЕН-KEENDNS/`. Архивы Light содержат GPL-3.0 и лицензии компонентов. Ядро Xray поставляется отдельно.
