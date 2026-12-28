# Token Pikeway

Token Pikeway is Pikeway's modified version of [TokenRouter](https://github.com/TokenFlux/TokenRouter),
which is itself derived from [Sub2API](https://github.com/Wei-Shaw/sub2api). It is operated by Pikeway and is
not affiliated with, authorised or endorsed by TokenFlux. Licence: LGPL-3.0-or-later, see [LICENSE](LICENSE).

## Working rules

- **This repository is public.** Never commit secrets, server addresses, customer data or account names.
- Base: branch `main` started from TokenRouter commit `b6c70182c` with its full history, so new TokenRouter
  commits are merged with git (`git fetch tokenrouter && git merge tokenrouter/main`).
- Sub2API shares no recent history. Its changes are reviewed one by one and reimplemented, never merged.
  Name the original commit in the commit message.
- Copy code only from projects whose licence allows it, and keep their notices.
- Put our code in new `pikeway_*` / `Pikeway*` files. Hooks in upstream files stay one line, marked `Pikeway`.
- Migrations of ours use numbers from 9000 so they never collide with upstream's.
- Nothing merged from another project goes live without a person's approval.
