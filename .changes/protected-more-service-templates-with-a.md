---
type: security
---
Protected more service templates with a generated login or API key

- A new service shows the generated values as `SERVICE_USER_*` and `SERVICE_PASSWORD_*` in its `Environment Variables`
- A login page or prompt of the app: `Apprise API`, `Changedetection`, `Dashy`, `Dozzle`, `Firefox`, `LibreOffice`, `Mailpit`, `MindsDB`, `Prefect`. An API key: `Docling`, `Honcho`, `Supertokens`. An MQTT login: `EMQX Enterprise`. A master password: `Odoo`
- A generated password replaces the default password: `Calibre Web Automated Book Downloader`, `Chibisafe`, `Hatchet`, `Joplin`, `Kuzzle`, `MetaMCP`, `NocoBase`, `Sequin`, `Stirling PDF`, `Windmill`
- A login proxy (`auth-proxy`) in front of the app: `Chroma`, `EmbyStat`, `FileFlows`, `Flipt`, `Glances`, `Heimdall`, `ImgCompress`, `Inngest`, `Mage AI`, `MeTube`, `Redis Insight`, `Spacebot`, `Syncthing`
- An existing service does not change. When it is open to the internet, set a password in the app, change a default password, or create the service again from the new template and move the data
