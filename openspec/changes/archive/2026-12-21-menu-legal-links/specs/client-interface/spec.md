# Client interface

## ADDED Requirements

### Requirement: Правовые ссылки в меню

В нижней части меню MUST быть ссылки Privacy Policy и Terms of Service, ведущие на публичные страницы `/privacy.html` и `/terms.html`. Страницы MUST открываться без входа в игру и содержать контакт `info@leasy.fun`.

#### Scenario: Открытие меню

- **WHEN** игрок открывает главное меню
- **THEN** внизу меню видны ссылки Privacy Policy и Terms of Service

#### Scenario: Публичный доступ к документам

- **WHEN** игрок или посетитель открывает `/privacy.html` или `/terms.html`
- **THEN** страница доступна без авторизации и содержит текст соответствующего документа и контакт поддержки
