
<img src=".github/assets/og.png" alt="Coolify" width="100%" />

[![release](https://shieldcn.dev/github/coollabsio/coolify/release.svg?variant=secondary&logo=coolify&label=Latest+Version)](https://github.com/coollabsio/coolify/releases) ![Docker Pulls](https://shieldcn.dev/docker/pulls/coollabsio/coolify.svg?variant=secondary) [![Discord Members](https://shieldcn.dev/discord/members/gTKMVqG3wu.svg?variant=secondary&label=Community)](https://coollabs.io/discord) [![last commit](https://shieldcn.dev/github/coollabsio/coolify/last-commit.svg?variant=secondary&logo=github&label=Recent+commit)](https://github.com/coollabsio/coolify/commits)

<br />

## What is Coolify?

Coolify is an open-source, self-hostable platform for deploying **any application, database, or service** on your own servers. It is an alternative to Heroku, Netlify, and Vercel.

It gives you the experience of a managed cloud platform while running on infrastructure you control. This could be a VPS, a bare-metal server, a Raspberry Pi, or even an old laptop running Linux. You only need an SSH connection.

Your configurations stay on your servers. If you stop using Coolify, your running resources continue to work and remain manageable.

Coolify is fully free and open source, as described in our [philosophy](https://coolify.io/philosophy), with an optional managed service, [Coolify Cloud](https://app.coolify.io). **Nothing is locked behind a paywall.**

<br />

## Screenshots

<table>
  <tr>
    <td align="left" colspan="2"><b>Dashboard: projects and servers at a glance</b></td>
  </tr>
  <tr>
    <td align="center">
      <img src=".github/assets/screenshots/dashboard-light.png" alt="Dashboard (light mode)" width="400" />
    </td>
    <td align="center">
      <img src=".github/assets/screenshots/dashboard-dark.png" alt="Dashboard (dark mode)" width="400" />
    </td>
  </tr>
  <tr>
    <td align="left" colspan="2"><b>Application configuration: deploy and configure any application</b></td>
  </tr>
  <tr>
    <td align="center">
      <img src=".github/assets/screenshots/application-light.png" alt="Application configuration (light mode)" width="400" />
    </td>
    <td align="center">
      <img src=".github/assets/screenshots/application-dark.png" alt="Application configuration (dark mode)" width="400" />
    </td>
  </tr>
  <tr>
    <td align="left" colspan="2"><b>Domains: custom domains with automatic HTTPS</b></td>
  </tr>
  <tr>
    <td align="center">
      <img src=".github/assets/screenshots/domains-light.png" alt="Domain management (light mode)" width="400" />
    </td>
    <td align="center">
      <img src=".github/assets/screenshots/domains-dark.png" alt="Domain management (dark mode)" width="400" />
    </td>
  </tr>
  <tr>
    <td align="left" colspan="2"><b>Server metrics: real-time CPU and memory monitoring</b></td>
  </tr>
  <tr>
    <td align="center">
      <img src=".github/assets/screenshots/metrics-light.png" alt="Server metrics (light mode)" width="400" />
    </td>
    <td align="center">
      <img src=".github/assets/screenshots/metrics-dark.png" alt="Server metrics (dark mode)" width="400" />
    </td>
  </tr>
  <tr>
    <td align="left" colspan="2"><b>Notifications: alerts via Discord, Telegram, Slack, and more</b></td>
  </tr>
  <tr>
    <td align="center">
      <img src=".github/assets/screenshots/notifications-light.png" alt="Notifications (light mode)" width="400" />
    </td>
    <td align="center">
      <img src=".github/assets/screenshots/notifications-dark.png" alt="Notifications (dark mode)" width="400" />
    </td>
  </tr>
</table>

<br />

## Key features

| Area | Highlights |
| :--- | :--- |
| **Deploy** | Any stack from GitHub, GitLab, Bitbucket, Gitea or a Docker image, via Railpack, Dockerfile or Compose, with auto-deploy, PR previews, webhooks, rolling updates & rollbacks |
| **Databases & services** | Deploy Postgres, MongoDB, Redis & more, plus 360+ one-click services |
| **Networking** | Reverse proxy with automatic HTTPS, custom domains & isolated Docker networks |
| **Servers** | Manage unlimited servers over SSH, or provision new ones from hosting providers |
| **Monitor** | Real-time metrics, logs, web terminal & health checks |
| **Operations** | Scheduled backups & tasks, environment variables & secrets, notifications |
| **Teams & integrations** | Teams with access control, plus a REST API, CLI & MCP server |

This is just a highlight — there's much more.

<br />

## Get started

Install Coolify on a supported server with one command:

```bash
curl -fsSL https://cdn.coollabs.io/coolify/install.sh | bash
```

Read the [installation guide](https://coolify.io/docs/start-with-self-hosted) for requirements. You can also review the [installation script](./scripts/install.sh) before you run it.

- [Choose your path](https://coolify.io/docs/choose-your-path) — self-host or use Coolify Cloud
- [Start with self-hosted](https://coolify.io/docs/start-with-self-hosted)
- [Start with Coolify Cloud](https://coolify.io/docs/start-with-cloud)
- [REST API](https://coolify.io/docs/api/overview)
- [CLI](https://coolify.io/docs/cli/what-is-the-coolify-cli)
- [MCP server](https://coolify.io/docs/mcp/what-is-mcp)

<br />

## Resources

- [Website](https://coolify.io)
- [Documentation](https://coolify.io/docs)
- [Discord community](https://coollabs.io/discord)
- [Discussions](https://github.com/coollabsio/coolify/discussions)
- [Support](https://coolify.io/docs/support)
- [Contribution guide](./CONTRIBUTING.md)
- [Code of conduct](./CODE_OF_CONDUCT.md)

<br />

## Donations

Coolify is free and open-source, with nothing locked behind a paywall, and we want to keep it that way. If Coolify is useful to you, please consider sponsoring to help fund its future development.

- [Sponsor Coolify](https://coolify.io/sponsorships)

Thank you for your support!

<br />

### Huge Sponsors

| Sponsor | Description |
| :--- | :--- |
| [Ginernet](https://ginernet.com/) | Hosting powerful servers in Spain |
| [SerpAPI](https://serpapi.com) | Google Search API — Scrape Google and other search engines from our fast, easy, and complete API. |
| [MVPS](https://www.mvps.net) | Cheap VPS servers at the highest possible quality |
| [ScreenshotOne](https://screenshotone.com) | Screenshot API for devs |
| [PrivateAlps](https://privatealps.net) | Cloud Services Provider, VPS, servers infrastructure for people who care about privacy and control |
| [Seibert Group](https://seibert.link/coolifysoftware) | Boost productivity company-wide with AI agents like Claude Code |
| [Contabo](https://contabo.com/en/coolify-vps/) | Cloud VPS & dedicated servers at unbeatable prices |

<br />

### Big Sponsors

| Sponsor | Description |
| :--- | :--- |
| [Vanaways](https://www.vanaways.co.uk) | New vans for sale and lease across the UK |
| [Cloudways](https://www.cloudways.com/en/?id=2125302) | Managed cloud hosting platform by DigitalOcean |
| [23M](https://23m.com) | Your experts for high-availability hosting solutions! |
| [Macarne](https://macarne.com) | Best IP Transit & Carrier Ethernet Solutions for Simplified Network Connectivity |
| [Hetzner](http://htznr.li/CoolifyXHetzner) | Server, cloud, hosting, and data center solutions |
| [Logto](https://logto.io) | The better identity infrastructure for developers |
| [Supadata](https://supadata.ai/) | Scrape YouTube, web, and files. Get AI-ready, clean data for your next project. |
| [Tolgee](https://tolgee.io) | The open source localization platform |
| [ArcJet](https://arcjet.com) | Advanced web security and performance solutions |
| [SupaGuide](https://supa.guide) | Your comprehensive guide to Supabase |
| [CodeRabbit](https://coderabbit.ai) | Cut Code Review Time & Bugs in Half |
| [Convex](https://convex.link/coolify.io) | Convex is the open-source reactive database for web app developers. |
| [GoldenVM](https://billing.goldenvm.com) | Premium virtual machine hosting solutions |
| [Comit International](https://comit.international) | New York Times award–winning contractor! |
| [Compai](https://www.trycomp.ai) | The open source compliance automation platform that does everything you need to get compliant, fast. Open source alternative to Drata & Vanta. |
| [Tigris](https://www.tigrisdata.com) | Modern S3 Alternative |
| [Blacksmith](https://blacksmith.sh) | Infrastructure automation platform |
| [JobsCollider](https://jobscollider.com/remote-jobs) | 30,000+ remote jobs for developers |
| [Darweb](https://darweb.nl/?ref=coolify.io&utm_source=coolify.io) | Design. Develop. Deliver. Specialized in 3D CPQ Solutions for eCommerce. |
| [Hostinger](https://www.hostinger.com/vps/coolify-hosting) | Web hosting and VPS solutions |
| [Mobb](https://vibe.mobb.ai/) | Secure Your AI-Generated Code to Unlock Dev Productivity |
| [Ubicloud](https://www.ubicloud.com) | Open source cloud infrastructure platform |
| [PFGLabs](https://pfglabs.com) | Build Real Projects with Golang |
| [JuxtDigital](https://juxtdigital.com) | Digital PR & AI Authority Building Agency |
| [SaasyKit](https://saasykit.com) | Complete SaaS starter kit for developers |
| [American Cloud](https://americancloud.com) | US-based cloud infrastructure services |
| [Greptile](https://www.greptile.com) | The AI Code Reviewer |
| [VPSDime](https://vpsdime.com/) | Cheap VPS Hosting - 4GB for $5/month |
| [ISHosting](https://ishosting.com/) | Hosting and VPS solutions |
| [NodePlus.ai](https://nodeplus.ai/) | AI that reads every system your business runs on |
| [Groundmail](https://groundmail.dev/lp/coolify/?utm_source=github&utm_medium=readme&utm_campaign=coollabsio-coolify) | Email API and SMTP relay for the apps you deploy |

<br />

### Small Sponsors

<a href="https://serverside.com/?utm_source=coolify.io"><img width="60px" alt="Serverside" src="https://cdn.coollabs.io/sponsors/serverside.svg"/></a>
<a href="https://darkvps.pro"><img width="60px" alt="DarkVPS" src="https://cdn.coollabs.io/sponsors/darkvps.png"/></a>
<a href="https://www.opensourcealternatives.to"><img width="60px" alt="Open Source Alternatives" src="https://cdn.coollabs.io/sponsors/opensourcealternatives.png"/></a>
<a href="https://onserva.com/"><img width="60px" alt="Onserva" src="https://onserva.com/icon.svg"/></a>
<a href="https://www.movavi.com/mac.html?utm_source=coolify.io"><img width="60px" alt="Movavi" src="https://cdn.coollabs.io/sponsors/movavi.png"/></a>
<a href="https://usefoil.com/"><img width="60px" alt="ABXY" src="https://usefoil.com/favicon.svg"/></a>
<a href="https://www.launchfa.st/?utm_source=coolify.io"><img width="60px" alt="LaunchFast Boilerplates" src="https://github.com/LaunchFast-Boilerplates.png"/></a>
<a href="https://www.netrouting.com/?utm_source=coolify.io"><img width="60px" alt="Netrouting" src="https://github.com/netroutingcom.png"/></a>
<a href="https://github.com/mindedtech"><img width="60px" alt="MindEd Tech" src="https://github.com/mindedtech.png"/></a>
<a href="https://youstable.com/?utm_source=coolify.io"><img width="60px" alt="YouStable" src="https://github.com/youstable.png"/></a>
<a href="https://transcript.lol/?utm_source=coolify.io"><img width="60px" alt="Transcript LOL" src="https://transcript.lol/logo.png"/></a>
<a href="https://www.autom.dev/?utm_source=coolify.io"><img width="60px" alt="Autom" src="https://cdn.coollabs.io/sponsors/autom.png"/></a>
<a href="https://www.huntapi.com/?utm_source=coolify.io"><img width="60px" alt="HuntAPI" src="https://cdn.coollabs.io/sponsors/huntapi.png"/></a>
<a href="https://ultraservers.com/?utm_source=coolify.io"><img width="60px" alt="ULTRASERVERS" src="https://github.com/ULTRASERVERS.png"/></a>
<a href="https://vibetone.com/?utm_source=coolify.io"><img width="60px" alt="VibeTone" src="https://github.com/vibetonefm.png"/></a>
<a href="https://www.piloterr.com/?utm_source=coolify.io"><img width="60px" alt="Piloterr" src="https://cdn.coollabs.io/sponsors/piloterr.svg"/></a>
<a href="https://yoxel.com/?utm_source=coolify.io"><img width="60px" alt="Alexey Panteleev" src="https://github.com/aspantel.png"/></a>
<a href="https://summyt.app?utm_source=coolify.io"><img width="60px" alt="SummYT - YouTube Summarizer" src="https://summyt.app/logo.svg"/></a>
<a href="https://xaman.app/?utm_source=coolify.io"><img width="60px" alt="Xaman" src="https://github.com/XamanApp.png"/></a>
<a href="https://monadical.com/?utm_source=coolify.io"><img width="60px" alt="Monadical" src="https://github.com/Monadical-SAS.png"/></a>
<a href="https://maas.engineering/?utm_source=coolify.io"><img width="60px" alt="Magic as a Service" src="https://github.com/magicasaservice.png"/></a>
<a href="https://fivemanage.com?utm_source=coolify.io"><img width="60px" alt="FiveManage" src="https://cdn.coollabs.io/sponsors/fivemanage.jpg"/></a>
<a href="https://cryptojobslist.com/?utm_source=coolify.io"><img width="60px" alt="Crypto Jobs List" src="https://github.com/cryptojobslist.png"/></a>
<a href="https://serpapi.com/?utm_source=coolify.io"><img width="60px" alt="SerpAPI" src="https://github.com/serpapi.png"/></a>
<a href="https://typebot.io/?utm_source=coolify.io"><img width="60px" alt="typebot" src="https://cdn.bsky.app/img/avatar/plain/did:plc:gwxcta3pccyim4z5vuultdqx/bafkreig23hci7e2qpdxicsshnuzujbcbcgmydxhbybkewszdezhdodv42m@jpeg"/></a>
<a href="https://360creators.com/?utm_source=coolify.io"><img width="60px" alt="360Creators" src="https://opencollective-production.s3.us-west-1.amazonaws.com/account-avatar/503e0953-bff7-4296-b4cc-5e36d40eecc0/icon-360creators.png"/></a>
<a href="https://capgo.app/?utm_source=coolify.io"><img width="60px" alt="Cap-go" src="https://github.com/cap-go.png"/></a>
<a href="https://cirun.io/?utm_source=coolify.io"><img width="60px" alt="Cirun" src="https://cdn.coollabs.io/sponsors/cirun-logo.png"/></a>
<a href="https://github.com/puls-digital-group"><img width="60px" alt="Puls Digital Group" src="https://github.com/puls-digital-group.png"/></a>
<a href="https://github.com/jonathanprl"><img width="60px" alt="Jonathan Pereira" src="https://github.com/jonathanprl.png"/></a>
<a href="https://outboundgateway.com/"><img width="60px" alt="OutboundGateway" src="https://github.com/OutboundGateway.png"/></a>
<a href="https://github.com/t4dt"><img width="60px" alt="T4DT GmbH" src="https://github.com/t4dt.png"/></a>
<a href="https://internetgarden.co/?utm_source=coolify.io"><img width="60px" alt="Internet Garden" src="https://cdn.coollabs.io/sponsors/internetgarden.ico"/></a>
<a href="https://evercam.io/?utm_source=coolify.io"><img width="60px" alt="Evercam" src="https://github.com/evercam.png"/></a>
<a href="https://web3.career/?utm_source=coolify.io"><img width="60px" alt="Web3 Jobs" src="https://cdn.coollabs.io/sponsors/web3jobs.png"/></a>
<a href="https://linkdr.com?utm_source=coolify.io"><img width="60px" alt="LinkDr" src="https://cdn.coollabs.io/sponsors/linkdr.svg"/></a>
<a href="https://arvensis.systems/?utm_source=coolify.io"><img width="60px" alt="Arvensis Systems" src="https://cdn.coollabs.io/sponsors/arvensis.png"/></a>
<a href="https://www.runpod.io/?utm_source=coolify.io"><img width="60px" alt="RunPod" src="https://cdn.coollabs.io/sponsors/runpod.svg"/></a>
<a href="http://gravitywiz.com/?utm_source=coolify.io"><img width="60px" alt="Gravity Wiz" src="https://github.com/gravitywiz.png"/></a>
<a href="https://www.uxwizz.com/?utm_source=coolify.io"><img width="60px" alt="UXWizz" src="https://github.com/UXWizz.png"/></a>
<a href="https://codext.link/coolify-io?utm_source=coolify.io"><img width="60px" alt="Codext" src="https://cdn.coollabs.io/sponsors/codext.jpg"/></a>
<a href="https://interviewpal.com"><img width="60px" alt="InterviewPal" src="https://cdn.coollabs.io/sponsors/interviewpal.svg"/></a>
<a href="https://decidable.no?utm_source=coolify.io"><img width="60px" alt="Decidable" src="https://github.com/Decidable-AS.png"/></a>
<a href="https://hosthavoc.com"><img width="60px" alt="Host Havoc" src="https://cdn.coollabs.io/sponsors/hosthavoc.png"/></a>
<a href="https://martiinii.dev"><img width="60px" alt="martiinii" src="https://github.com/martiinii.png"/></a>
<a href="https://bragly.io"><img width="60px" alt="Bragly" src="https://cdn.coollabs.io/sponsors/bragly.png"/></a>
<a href="https://github.com/pckt-sh"><img width="60px" alt="pckt.sh" src="https://github.com/pckt-sh.png"/></a>
<a href="https://www.blogseo.io"><img width="60px" alt="BlogSEO" src="https://cdn.coollabs.io/sponsors/blogseo.png"/></a>
<a href="https://www.innovapps.de"><img width="60px" alt="Innovapps" src="https://github.com/Innovapps-de.png"/></a>
<a href="https://hetscale.com/go/coolify?utm_source=coolify.io&utm_medium=sponsor"><img width="60px" alt="Hetscale" src="https://cdn.coollabs.io/sponsors/hetscale.svg"/></a>
<a href="https://n8n.io/?utm_source=coolify.io"><img width="60px" alt="n8n" src="https://cdn.coollabs.io/sponsors/n8n.jpg"/></a>
<a href="https://wrightagency.co/?utm_source=coolify.io"><img width="60px" alt="Wright Agency" src="https://cdn.coollabs.io/sponsors/wrightagency.png"/></a>
<a href="https://dawarich.app/?utm_source=coolify.io"><img width="60px" alt="Dawarich" src="https://cdn.coollabs.io/sponsors/dawarich.png"/></a>

...and many more at [GitHub Sponsors](https://github.com/sponsors/coollabsio)

<br />

## Star History

<p align="center">
  <a href="https://star-history.com/#coollabsio/coolify&Date"><img alt="Star history chart" src="https://shieldcn.dev/chart/github/stars/coollabsio/coolify.svg?theme=violet&amp;font=geist&amp;icon=coolify" /></a>
</p>
