# Client interface

## MODIFIED Requirements

### Requirement: Попап поддержки

Кнопка SUPPORT MUST открывать попап поддержки. В попапе MUST быть текст «For any questions and suggestions contact: info@leasy.fun», строка «YouTube: @LeasyFun» со ссылкой на `https://www.youtube.com/@LeasyFun` и строка «Instagram: link_soon», а также иконки YouTube и Instagram рядом с соответствующими строками. Адрес `info@leasy.fun` MUST быть ссылкой `mailto:`. Попап MUST закрываться по Escape, клику вне окна и кнопке закрытия.

#### Scenario: Содержимое попапа поддержки

- **WHEN** попап поддержки открыт
- **THEN** в нём есть текст для вопросов и предложений, адрес `info@leasy.fun`, ссылка на YouTube-канал и строки YouTube и Instagram сопровождаются иконками

#### Scenario: Переход на YouTube

- **WHEN** игрок нажимает на строку YouTube в попапе поддержки
- **THEN** в новой вкладке открывается `https://www.youtube.com/@LeasyFun`

#### Scenario: Закрытие попапа поддержки

- **WHEN** игрок нажимает Escape, кликает вне попапа или на кнопку закрытия
- **THEN** попап закрывается и меню остаётся доступным
