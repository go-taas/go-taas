## [1.151.2](https://github.com/go-taas/go-taas/compare/v1.151.1...v1.151.2) (2026-12-24)


### Bug Fixes

* **billing:** split cached prompt tokens at pricing time ([b53fec4](https://github.com/go-taas/go-taas/commit/b53fec4076ba339a5ae454baf0374b2728428425))

## [1.151.1](https://github.com/go-taas/go-taas/compare/v1.151.0...v1.151.1) (2026-12-24)


### Bug Fixes

* **billing:** charge cache hits at the input rate when no cache rate is set ([0a36bce](https://github.com/go-taas/go-taas/commit/0a36bce7116914f77f2bcbd3419cf77d0f731ce2))
* **billing:** keep the configured cache rate; reject a wrong-typed cached_tokens ([61c3663](https://github.com/go-taas/go-taas/commit/61c3663651cf438b32f6746d2e08dd575a4ee3ab))
* **provider:** bill nested cache hits once and tolerate bad details ([476ea3c](https://github.com/go-taas/go-taas/commit/476ea3ca7796d164bf20bffcadc60daac24f925d))
* **provider:** read cached tokens from prompt_tokens_details ([fca6066](https://github.com/go-taas/go-taas/commit/fca606699a9ad4b0cc2120a934bc3ad37824a476))

# [1.151.0](https://github.com/go-taas/go-taas/compare/v1.150.0...v1.151.0) (2026-12-22)


### Features

* **helm:** route /api directly to the server on the console gateway ([15d1b6f](https://github.com/go-taas/go-taas/commit/15d1b6f9db9b853b65ab09640d875195a858412a))

# [1.150.0](https://github.com/go-taas/go-taas/compare/v1.149.3...v1.150.0) (2026-12-17)


### Features

* **helm:** give the control plane its own chart-owned gateway ([733d53d](https://github.com/go-taas/go-taas/commit/733d53d4c7156f00bda546b2c3d19f8544e27350))

## [1.149.3](https://github.com/go-taas/go-taas/compare/v1.149.2...v1.149.3) (2026-12-17)


### Bug Fixes

* **server:** ignore forwarding headers that do not carry an IP address ([48c1fa8](https://github.com/go-taas/go-taas/commit/48c1fa86169140739c81723859cf33787c39596c))

## [1.149.2](https://github.com/go-taas/go-taas/compare/v1.149.1...v1.149.2) (2026-12-12)


### Bug Fixes

* **registry:** do not read an image digest as the tag ([94a1ce0](https://github.com/go-taas/go-taas/commit/94a1ce0fc1f8c5a2010015e9f59495ab4d67427b))

## [1.149.1](https://github.com/go-taas/go-taas/compare/v1.149.0...v1.149.1) (2026-12-09)


### Bug Fixes

* **analytics:** fleet-wide admin views, request counts and page polish ([2963f12](https://github.com/go-taas/go-taas/commit/2963f1229b1ce0e9da1e326533bdfb31c457c923))

# [1.149.0](https://github.com/go-taas/go-taas/compare/v1.148.1...v1.149.0) (2026-12-09)


### Features

* **analytics:** redesign cost, forecast and optimization around the hierarchy ([6588f02](https://github.com/go-taas/go-taas/commit/6588f02b6cb4ef364be609472911f0f23797bd03))

## [1.148.1](https://github.com/go-taas/go-taas/compare/v1.148.0...v1.148.1) (2026-12-09)


### Bug Fixes

* **usage:** theme-aware dashboard colors and display names instead of ids ([b7111d9](https://github.com/go-taas/go-taas/commit/b7111d9dcdc1714ebfce7fc7ead3f5a0c2d21476))

# [1.148.0](https://github.com/go-taas/go-taas/compare/v1.147.1...v1.148.0) (2026-12-09)


### Features

* **usage:** replace the per-key usage page with a platform usage dashboard ([627077e](https://github.com/go-taas/go-taas/commit/627077ee25acfdd1bafc8fe69d939b5defec9a1e))

## [1.147.1](https://github.com/go-taas/go-taas/compare/v1.147.0...v1.147.1) (2026-12-09)


### Bug Fixes

* **console:** localize the provider pages' remaining hardcoded copy ([21292d9](https://github.com/go-taas/go-taas/commit/21292d95a954efe45eba406f37dc90fa993affe7))

# [1.147.0](https://github.com/go-taas/go-taas/compare/v1.146.0...v1.147.0) (2026-12-09)


### Features

* **console:** polish provider pages and price provider models in place ([bc86ef3](https://github.com/go-taas/go-taas/commit/bc86ef3b913b7a80ed690bf853aaf94c581f8afd))
* **provider:** sync curated provider-model prices into the billing matrix ([0c57c8d](https://github.com/go-taas/go-taas/commit/0c57c8da0cf5fb8920704d09c27f1d81248acabe))

# [1.146.0](https://github.com/go-taas/go-taas/compare/v1.145.0...v1.146.0) (2026-12-07)


### Features

* **console:** expose TPM and input-token quota dimensions ([4f29b29](https://github.com/go-taas/go-taas/commit/4f29b2924949c270f3de9b465f55bae694f33c5b))

# [1.145.0](https://github.com/go-taas/go-taas/compare/v1.144.2...v1.145.0) (2026-12-07)


### Features

* **quota:** enforce TPM, concurrency and input-token limits in the data plane ([9598789](https://github.com/go-taas/go-taas/commit/9598789b13ecbfe3910658106ce3c2eedddcf4a0))

## [1.144.2](https://github.com/go-taas/go-taas/compare/v1.144.1...v1.144.2) (2026-12-07)


### Bug Fixes

* **helm:** cache-bust the gateway plugin artifact URL ([4d409e7](https://github.com/go-taas/go-taas/commit/4d409e781467c582382595bbe427ad73e8233486))

## [1.144.1](https://github.com/go-taas/go-taas/compare/v1.144.0...v1.144.1) (2026-12-07)


### Bug Fixes

* **gateway:** reject streams that opt out of usage metering ([0ec3602](https://github.com/go-taas/go-taas/commit/0ec360292bf44b4a8deaa6f73822f367455fa627))
* **security:** close gateway authz and metering bypasses, guard webhook SSRF ([a22b9b8](https://github.com/go-taas/go-taas/commit/a22b9b86cd560a1d7bbc44de82ed13f80e9d92dc))

# [1.144.0](https://github.com/go-taas/go-taas/compare/v1.143.2...v1.144.0) (2026-12-07)


### Bug Fixes

* **web:** keep the deployment-history actor on one line ([28cb481](https://github.com/go-taas/go-taas/commit/28cb4818c0eb65824b3a0d9838bf6b868c907b18))


### Features

* **web:** localize, widen and line-split the deployment history table ([a66815a](https://github.com/go-taas/go-taas/commit/a66815a8c181d590c06dff9834038ad728cb1693))

## [1.143.2](https://github.com/go-taas/go-taas/compare/v1.143.1...v1.143.2) (2026-12-07)


### Bug Fixes

* **infer:** record the operator, not the organization, in deployment history ([51f11b3](https://github.com/go-taas/go-taas/commit/51f11b38fb2adb6a3b416b4bf505a5d48a13ff53))

## [1.143.1](https://github.com/go-taas/go-taas/compare/v1.143.0...v1.143.1) (2026-12-07)


### Bug Fixes

* **web:** render row action menus in a portal so nothing clips them ([91a4f27](https://github.com/go-taas/go-taas/commit/91a4f27faa27435ed930cb7d462c971f89f3744d))

# [1.143.0](https://github.com/go-taas/go-taas/compare/v1.142.2...v1.143.0) (2026-12-07)


### Bug Fixes

* **web:** align the service list columns and stop header wrapping ([b0585e0](https://github.com/go-taas/go-taas/commit/b0585e0175f84d3201a4d94738292d62454f8d6c))


### Features

* **provider:** offer the common model providers as presets ([c062721](https://github.com/go-taas/go-taas/commit/c06272168e2b1696a002b7f483e28dfd593751b1))

## [1.142.2](https://github.com/go-taas/go-taas/compare/v1.142.1...v1.142.2) (2026-12-07)


### Bug Fixes

* **nano:** refuse XNO amounts above the 128-bit raw ceiling ([75b4ecb](https://github.com/go-taas/go-taas/commit/75b4ecbb82570b273dca47bfab335e1362836fca))

## [1.142.1](https://github.com/go-taas/go-taas/compare/v1.142.0...v1.142.1) (2026-12-04)


### Bug Fixes

* **helm:** scrape engine metrics through the KServe workload Service ([c492b4e](https://github.com/go-taas/go-taas/commit/c492b4ee11286da9f427af8be2640c342717e94a))
* **metrics:** sample Prometheus on the requested range ([83e7236](https://github.com/go-taas/go-taas/commit/83e7236972cf84506a3bd17522cfd24d68c18d1c))

# [1.142.0](https://github.com/go-taas/go-taas/compare/v1.141.1...v1.142.0) (2026-12-04)


### Bug Fixes

* **deploy:** attach the gateway plugin to the data-plane listener ([684fd42](https://github.com/go-taas/go-taas/commit/684fd423c54d5d7a9557066c8572adec65dd5b59))


### Features

* **serve:** route models through the KServe endpoint picker ([65ffcbc](https://github.com/go-taas/go-taas/commit/65ffcbc95cf534ad9e9dc6358b78042047552697))

## [1.141.1](https://github.com/go-taas/go-taas/compare/v1.141.0...v1.141.1) (2026-12-04)


### Bug Fixes

* **web:** give the subject picker a readable surface and hover text ([8305554](https://github.com/go-taas/go-taas/commit/8305554966c887548f4812c2b809b12a93c94c97))
* **web:** open the subject picker on a click, not only focus ([f60cd4e](https://github.com/go-taas/go-taas/commit/f60cd4e1540f914a33e723e6c1d99d7db6893845))

# [1.141.0](https://github.com/go-taas/go-taas/compare/v1.140.0...v1.141.0) (2026-12-04)


### Features

* **infer,web:** enforce the service access policy on LLM calls ([c9f3218](https://github.com/go-taas/go-taas/commit/c9f3218e0922e65231e95c1c0a6e08004bb8384b))

# [1.140.0](https://github.com/go-taas/go-taas/compare/v1.139.0...v1.140.0) (2026-12-04)


### Features

* **web:** group the service header utilities and stage access policy ([d4ead11](https://github.com/go-taas/go-taas/commit/d4ead114fd525362796cb976190c78e5cc875fe0))

# [1.139.0](https://github.com/go-taas/go-taas/compare/v1.138.0...v1.139.0) (2026-12-04)


### Bug Fixes

* **web:** keep long values inside their spec-grid column ([8a3e938](https://github.com/go-taas/go-taas/commit/8a3e93899bfc644c181477f4285aa228e487f6d0))


### Features

* **infer,web:** adjust spec without TP/PP and lock the vGPU shape ([e94c5b1](https://github.com/go-taas/go-taas/commit/e94c5b1ec7a8b36bd792e9dc61c20ab58af8697e))

# [1.138.0](https://github.com/go-taas/go-taas/compare/v1.137.1...v1.138.0) (2026-12-04)


### Bug Fixes

* **controller:** judge a retry by its new ReplicaSet and heal stale failures ([c2b94a7](https://github.com/go-taas/go-taas/commit/c2b94a7ffe7d5fb6fde510e62ff5c5ea136f3880))
* **infer:** reject a deploy whose storage backend is not configured ([6e6d869](https://github.com/go-taas/go-taas/commit/6e6d869f980148c829e1764b50fc985adf2efb48))


### Features

* **infer:** project image, vGPU mode and pool name for the console ([f2867b6](https://github.com/go-taas/go-taas/commit/f2867b608616206b5c0932f6a3ea7fe500e7b775))
* **web:** service list mode and detail lifecycle actions ([1f80f90](https://github.com/go-taas/go-taas/commit/1f80f905b595da2a6ccfb9041cec912d803a6cb7))

## [1.137.1](https://github.com/go-taas/go-taas/compare/v1.137.0...v1.137.1) (2026-12-04)


### Bug Fixes

* **vgpu:** measure pool utilization from member slice capacity ([9523bd7](https://github.com/go-taas/go-taas/commit/9523bd72b8acf8b2b3ea2d708b02f120c62e40ff))
* **web:** give inline panel action rows the storage-page button row ([911f704](https://github.com/go-taas/go-taas/commit/911f7048e0b3b827a407eb7c5f5fb5ecf3831494))
* **web:** keep page-header actions in one compact group ([2203a9a](https://github.com/go-taas/go-taas/commit/2203a9a1a5ea0da2d3d77e9b98e97e1aadc5d64c))

# [1.137.0](https://github.com/go-taas/go-taas/compare/v1.136.0...v1.137.0) (2026-12-04)


### Features

* **web:** open the template create form as an inline panel ([e265181](https://github.com/go-taas/go-taas/commit/e26518178c452ee38bb35dfb9bdf3500917c34bc))

# [1.136.0](https://github.com/go-taas/go-taas/compare/v1.135.0...v1.136.0) (2026-12-03)


### Bug Fixes

* **infer:** refuse to autoscale a shared-GPU service ([fd52569](https://github.com/go-taas/go-taas/commit/fd52569a1f86dd477f24b8123f040184273646bf))


### Features

* **infer:** resolve the model version on deploy and fix the shared-GPU shape ([fed7b8f](https://github.com/go-taas/go-taas/commit/fed7b8fa6926ce587509e26d0ece59eaa029cf42))
* **web:** simplify the deploy form ([4183deb](https://github.com/go-taas/go-taas/commit/4183deb6bc332e849db2604d93af17685b62bd20))

# [1.135.0](https://github.com/go-taas/go-taas/compare/v1.134.0...v1.135.0) (2026-12-03)


### Bug Fixes

* **accelerator:** report physical cards and vGPU slots, not mixed units ([0f2ea67](https://github.com/go-taas/go-taas/commit/0f2ea671067fc33d7e5b876995e90e0d64c5f93c))
* **controller:** bound model warmup seed retries and report the failure ([77e1425](https://github.com/go-taas/go-taas/commit/77e14258abf1279d68da60b77b23a01387ba691a))
* **controller:** preserve the lease takeover counter across graceful releases ([62ca0a8](https://github.com/go-taas/go-taas/commit/62ca0a8b47cb6b9f4604604e0ddf0f64bb86a860))
* **controller:** quote the transfer error and drop the terminal seed job ([f2feb03](https://github.com/go-taas/go-taas/commit/f2feb037fb77012a294fbac3244165b80e89bf69))
* **controller:** retry the graceful lease release on a lost race ([34031bb](https://github.com/go-taas/go-taas/commit/34031bb5069ce7893aef1d6a10ed08d306f22cc6))
* **vgpu:** match pool membership on every node label ([7e42deb](https://github.com/go-taas/go-taas/commit/7e42debb00b55378f1b1bbd96cd1c5d2baa7fe29))


### Features

* **web:** explain the vGPU placement policies on the pool page ([614e580](https://github.com/go-taas/go-taas/commit/614e58022f2c804f5e5c17d592867afb3885d248))
* **web:** split whole-card and vGPU capacity on the accelerator page ([1be035c](https://github.com/go-taas/go-taas/commit/1be035c35789accbe4fe9e35ea61ee8d3e6a07a2))

# [1.134.0](https://github.com/go-taas/go-taas/compare/v1.133.0...v1.134.0) (2026-12-02)


### Bug Fixes

* **controller:** stop reconciling before releasing the lease on shutdown ([f21c53f](https://github.com/go-taas/go-taas/commit/f21c53fc4728dbfad34eb6a9ac6e1f5d108b8730))


### Features

* **controller:** elect one active replica through a Kubernetes Lease ([d2e84ae](https://github.com/go-taas/go-taas/commit/d2e84ae4f40cf7d5e4e6dd4b1c46526753e7bf2f))

# [1.133.0](https://github.com/go-taas/go-taas/compare/v1.132.1...v1.133.0) (2026-11-30)


### Bug Fixes

* **image:** delete the Harbor artifact before dropping the catalog row ([25ec9d2](https://github.com/go-taas/go-taas/commit/25ec9d26845ebdedcd22f542765c877bb6fa25b4))
* **web:** refresh the image catalog when an import finishes ([8b781fe](https://github.com/go-taas/go-taas/commit/8b781fed7f568b2fe320620f29129695f56741e4))


### Features

* **web:** pick the template card type from the live cluster inventory ([8f3fcb0](https://github.com/go-taas/go-taas/commit/8f3fcb08e4c5c65cebb113dbb7b6ccbc47b7a4f9))

## [1.132.1](https://github.com/go-taas/go-taas/compare/v1.132.0...v1.132.1) (2026-11-27)


### Bug Fixes

* **model:** delete object-store weights with the model ([23a27fe](https://github.com/go-taas/go-taas/commit/23a27fef05ac0e3af08be6ac4396438531c36e40))
* **model:** warm a live cache on the node group that was asked for ([3d56da1](https://github.com/go-taas/go-taas/commit/3d56da17fd02ce557a11830d503d2b6d1d5ac635))

# [1.132.0](https://github.com/go-taas/go-taas/compare/v1.131.0...v1.132.0) (2026-11-26)


### Bug Fixes

* **model:** return upload timestamps as unix seconds ([b49e0e2](https://github.com/go-taas/go-taas/commit/b49e0e2df61c6a4595d1fa6f79c529fff817e9c9))
* **transfer:** show the total when copying an object-store prefix ([4930ba3](https://github.com/go-taas/go-taas/commit/4930ba32d79f758f73779d488dc5dd8aff594b99))
* **web:** show a resumed upload as uploading at once ([5fa2e09](https://github.com/go-taas/go-taas/commit/5fa2e0950d629c20ab3256abd35b7a87694433dd))
* **web:** translate the upload transfer operation ([636abbf](https://github.com/go-taas/go-taas/commit/636abbfdcbc2bc69de8e49902caad0eb4dd38b0f))


### Features

* **web:** keep model uploads running across in-console navigation ([4eef326](https://github.com/go-taas/go-taas/commit/4eef326d5966430af9761c81972629e12b9f52f4))

# [1.131.0](https://github.com/go-taas/go-taas/compare/v1.130.0...v1.131.0) (2026-11-26)


### Features

* **transfer:** report the store-write phase so progress never freezes at 100% ([4749cda](https://github.com/go-taas/go-taas/commit/4749cda29daecb7b9b264bd7bc902635858b5e90))
* **web:** show the transfer phase next to the progress ([5e04dfd](https://github.com/go-taas/go-taas/commit/5e04dfdb9365b6e4ef08893a5b1699ac83864eca))

# [1.130.0](https://github.com/go-taas/go-taas/compare/v1.129.0...v1.130.0) (2026-11-25)


### Bug Fixes

* **controller:** only fail a transfer when its job ends ([82ab1de](https://github.com/go-taas/go-taas/commit/82ab1dedac681cde1844038bea306e9b4a956d09))
* **model:** retry and resume hub downloads after a truncated stream ([1adfb5b](https://github.com/go-taas/go-taas/commit/1adfb5b26c7aa8b666f30dd0cfe8f849152bd9f9))


### Features

* **image:** panel-based import and upload with history and progress ([6a18a3f](https://github.com/go-taas/go-taas/commit/6a18a3f8d483ea4308d8dd2fbb7051946d785344))

# [1.129.0](https://github.com/go-taas/go-taas/compare/v1.128.0...v1.129.0) (2026-11-25)


### Bug Fixes

* **accelerator:** report labeled cards when the device plugin is absent ([7fc839a](https://github.com/go-taas/go-taas/commit/7fc839a14fb07cea5496ddb858c6ae8f662820bc))
* **audit:** default the list range to the full queryable window ([38a78b6](https://github.com/go-taas/go-taas/commit/38a78b673b695fcc52d74a7fbaa4efd2fe9f0e4d))
* **console:** align model tab actions and hints ([76dc5c0](https://github.com/go-taas/go-taas/commit/76dc5c0069d0eefadc769996e71797538620dc22))
* **console:** keep job error tooltips visible in scrolling tables ([33bb2af](https://github.com/go-taas/go-taas/commit/33bb2af2ecf3a5d6f9eb4e7d57d7fcff86c6dde3))
* **console:** keep the transfer dialog usable after models load ([2ea8310](https://github.com/go-taas/go-taas/commit/2ea8310962c20e60e5f37947a1f4abdb9b498eb5))
* **console:** keep the warm-model dialog usable after models load ([2494155](https://github.com/go-taas/go-taas/commit/249415532b1a013824bc03c722ce4a577501677b))
* **console:** move the scope switch into the account block ([530f768](https://github.com/go-taas/go-taas/commit/530f768fd0edcc46e5442d6bf2ea132288f3cfc9))
* **console:** read warmup rows from the warmups field ([1e52e16](https://github.com/go-taas/go-taas/commit/1e52e1623572a9f32cc3b08f00bf187033fb6b96))
* **controller:** label warmup node group nodes for KServe agent ([690d140](https://github.com/go-taas/go-taas/commit/690d140a1890c1fceb4a83e5199700719bbd499e))
* **controller:** let serving pods read group-owned weights ([169a52d](https://github.com/go-taas/go-taas/commit/169a52d00b1a274ae71396a1328873413d92f082))
* **controller:** skip hub source backend for download jobs ([b57315f](https://github.com/go-taas/go-taas/commit/b57315f0a7331bcea631d0b051acedc5f5efe643))
* **controller:** use go-taas.com prefix for transfer and warmup labels ([25e1a4c](https://github.com/go-taas/go-taas/commit/25e1a4c2c3d0b8ba5e7c1e65fafa93d7c02213fa))
* **image:** answer over-long source credentials with a bad request ([d370525](https://github.com/go-taas/go-taas/commit/d3705256dd16110a94350b6b5176e6560adf38ed))
* **image:** raise the source password limit to 2048 characters ([a68fc70](https://github.com/go-taas/go-taas/commit/a68fc70cfb93fb6ee865f5bb84ee06c8774c7a91))
* **model:** adopt transfer targets so model deletion frees weights ([ad935ea](https://github.com/go-taas/go-taas/commit/ad935eaa8d77c31695a7f2bc1341d3051209e1f8))
* **model:** drop the composed upload archive once it is consumed ([4533c11](https://github.com/go-taas/go-taas/commit/4533c11500bc512f95e3cfe380f3592cec0f3ca0))
* **model:** keep a resumed part instead of storing it twice ([a97be5a](https://github.com/go-taas/go-taas/commit/a97be5a67c1b846dc84cf99a0a8adcc6f495fd7c))
* **model:** keep upload rows migratable and uploaded weights usable ([4fba551](https://github.com/go-taas/go-taas/commit/4fba551d07bce6107e32e273ae0c6a6ba3697c9f))
* **model:** list ready warmups first and show delete errors in dialog ([a81e0e9](https://github.com/go-taas/go-taas/commit/a81e0e9c32d16077b87ed5d63ae83e613da5805b))
* **model:** queue hub downloads for object storage backends ([e92f520](https://github.com/go-taas/go-taas/commit/e92f520dbaa11989dfb9133dcd4daf1052cad7e3))
* **model:** reject hub downloads on the generic transfer endpoint ([6cad2ef](https://github.com/go-taas/go-taas/commit/6cad2efe5fd6b23bdd8b4f8474b491b64b5dc4c0))
* **model:** remove empty weight parents when deleting a model ([52ab438](https://github.com/go-taas/go-taas/commit/52ab43826b7bd044cb804bee5e5650ffb9e3d483))
* **model:** report live transfer progress on model downloads ([067c30f](https://github.com/go-taas/go-taas/commit/067c30f7f78e98cd64aab2ab508830f8ae38bb5c))
* **model:** report the default backend for legacy versions ([1ae9921](https://github.com/go-taas/go-taas/commit/1ae99210538e1250447982f84f697870bb89eab6))
* **model:** resolve real weight size for warmups ([772cf4a](https://github.com/go-taas/go-taas/commit/772cf4aa1896f1a710d2fad15a40f977044b437a))
* **server:** serve the upload list on the collection path ([4ed97fd](https://github.com/go-taas/go-taas/commit/4ed97fd04d061bdf81ea6bc76916be153f9dc46a))
* **transfer:** upload hub downloads to object storage ([1b9eed5](https://github.com/go-taas/go-taas/commit/1b9eed5824c9b3b3a762beba12de6e3a23aaac6f))
* **web:** expand the local upload form in place, not as an overlay ([70a7a08](https://github.com/go-taas/go-taas/commit/70a7a0884ebf7de1415ad964d5e63fa9993fe49e))
* **web:** fold the form after a submit and split it from the job list ([c9f9d1a](https://github.com/go-taas/go-taas/commit/c9f9d1a7710c204c08f3965ad882432358f758cf))
* **web:** put upload tasks in the upload panel and drop it when downloads open ([db6140f](https://github.com/go-taas/go-taas/commit/db6140f11b083b7221b45f5ad3af46f79f1b3477))


### Features

* **console:** open the warm dialog from a model row ([925dd54](https://github.com/go-taas/go-taas/commit/925dd547f234d091966ef8652e1cdfebfc8f0de5))
* **controller:** default whole-card pods to Volcano priorities ([bfc95b0](https://github.com/go-taas/go-taas/commit/bfc95b026803b99de77d19ae4583c4a810cbbd5d))
* **deploy:** configure chunked upload and remove nginx body cap ([2f5af6c](https://github.com/go-taas/go-taas/commit/2f5af6c3329a75bc8122e8a7967a45924701f787))
* **model:** add resumable chunked model upload ([a33eea4](https://github.com/go-taas/go-taas/commit/a33eea4fdaefbdcc117459ef9e7645a81f721217))
* **model:** let an interrupted local upload be resumed ([d65a4ed](https://github.com/go-taas/go-taas/commit/d65a4ed84bf87b2f5efdecaf2ab5123ca6f7b817))
* **model:** move model weights between storage backends ([a6ff19b](https://github.com/go-taas/go-taas/commit/a6ff19b731e9096b69795e7ab0114316f6b156c9))
* **model:** select storage backends and surface job errors ([9f62e42](https://github.com/go-taas/go-taas/commit/9f62e42748b75aa736e8c2d65b855818a41aaf0d))
* **web:** add transfer action to model catalog rows ([32b6691](https://github.com/go-taas/go-taas/commit/32b6691d4d708a1a22b375de5bcd35c12e77d311))
* **web:** move image and engine-template nav entries above inference services ([263f90c](https://github.com/go-taas/go-taas/commit/263f90c36f891f49221e67c182765490e0fa6fd5))
* **web:** resumable chunked model upload UI ([2468466](https://github.com/go-taas/go-taas/commit/2468466792887bc6dd365659fbf3f3cce6055176))

# [1.128.0](https://github.com/go-taas/go-taas/compare/v1.127.0...v1.128.0) (2026-11-20)


### Bug Fixes

* **accelerator:** read Enflame driver version label ([09e2019](https://github.com/go-taas/go-taas/commit/09e201951c056b7833c9908d0cdf6df4221a38c4))


### Features

* **accelerator:** detect vendors from GPU operator labels ([bdc5915](https://github.com/go-taas/go-taas/commit/bdc5915d84b979d7c2321fecdff3740bd09e86b6))

# [1.127.0](https://github.com/go-taas/go-taas/compare/v1.126.1...v1.127.0) (2026-11-20)


### Features

* **model:** manage warmup node groups in operations and fold model workflows into models ([cc79ba7](https://github.com/go-taas/go-taas/commit/cc79ba7e22b109aec8ea4764ef5317812f143b68))

## [1.126.1](https://github.com/go-taas/go-taas/compare/v1.126.0...v1.126.1) (2026-11-20)


### Bug Fixes

* **controller:** seed object-store warmup caches and honor cache delivery ([48bcb20](https://github.com/go-taas/go-taas/commit/48bcb20e1fc2e407cd743852914ee30e2f4966db))

# [1.126.0](https://github.com/go-taas/go-taas/compare/v1.125.0...v1.126.0) (2026-11-20)


### Features

* **model:** serve weights from configured storage backends ([024c17e](https://github.com/go-taas/go-taas/commit/024c17e3ecca87cf4f622be2210873fe21730668))

# [1.125.0](https://github.com/go-taas/go-taas/compare/v1.124.0...v1.125.0) (2026-11-19)


### Bug Fixes

* **helm:** create provisioned storage claims in the transfer namespace ([5f81c55](https://github.com/go-taas/go-taas/commit/5f81c55782c73b21b6a8491e6ee0a59dfbb58ba8))
* **model:** seed pvc warmup caches and wire serving to storage backend ([8dd7a60](https://github.com/go-taas/go-taas/commit/8dd7a609fd3c8447d87d4c6fc62d941882c36dd1))


### Features

* **model:** add pluggable storage, transfer jobs and model warmup ([575f5cd](https://github.com/go-taas/go-taas/commit/575f5cd0387432fb7a2ab5c982990967f959214c))

# [1.124.0](https://github.com/go-taas/go-taas/compare/v1.123.0...v1.124.0) (2026-11-19)


### Features

* **console:** paginate optimization recommendations ([63fb4a9](https://github.com/go-taas/go-taas/commit/63fb4a9d31792373eb804adc73cf83bacddb2952))

# [1.123.0](https://github.com/go-taas/go-taas/compare/v1.122.0...v1.123.0) (2026-11-19)


### Features

* **console:** paginate every platform admin list page ([f406aea](https://github.com/go-taas/go-taas/commit/f406aea17b4ec5f159da76d676e391097d0e21e4))

# [1.122.0](https://github.com/go-taas/go-taas/compare/v1.121.0...v1.122.0) (2026-11-19)


### Bug Fixes

* **audit:** paginate the admin audit log and prefer human actor identities ([f07eaf2](https://github.com/go-taas/go-taas/commit/f07eaf2fe9d8b31e480d14e65117210b501ef32d))
* **audit:** resolve actor names past non-uuid actor ids ([d4431b9](https://github.com/go-taas/go-taas/commit/d4431b9ec66935ef7cd778c7e25390ab30e52b10))
* **tenancy:** attribute organization changes to the real caller ([15800e6](https://github.com/go-taas/go-taas/commit/15800e618944c3f72d7a8844f4b7d12137774517))


### Features

* **platform:** streamline admin console and model catalog ([2c5b256](https://github.com/go-taas/go-taas/commit/2c5b256fab7de88c306dfdb7a577cf37d88f4785))

# [1.121.0](https://github.com/go-taas/go-taas/compare/v1.120.0...v1.121.0) (2026-11-19)


### Bug Fixes

* **auth:** protect the bootstrap admin from being disabled ([1ec3223](https://github.com/go-taas/go-taas/commit/1ec3223b1ce6de38b6d635fe5e79ae6836a8025e))
* **auth:** protect the bootstrap and platform administrators ([4923f0d](https://github.com/go-taas/go-taas/commit/4923f0dbd136165b4aa0c339e7753a9f691684b8))
* **auth:** sign in when registering a local account ([82aa49d](https://github.com/go-taas/go-taas/commit/82aa49db4a4db5314257fbb37446fd66221edaff))
* **auth:** validate emails and report verification delivery failures ([e7b4cf7](https://github.com/go-taas/go-taas/commit/e7b4cf7d0c1e6659f1ac4f8b4506c68fc1f9d753))
* **web:** keep dialog actions inside the panel ([770a013](https://github.com/go-taas/go-taas/commit/770a0130b8f62d7e49d87ceeb7ea98b28b3484da))
* **web:** unify user roles and surface user-management outcomes ([11e8ad8](https://github.com/go-taas/go-taas/commit/11e8ad872825ee4272c65b9acbd424e48d11f117))


### Features

* **auth:** drop tenant memberships when deleting a user ([df2a2f8](https://github.com/go-taas/go-taas/commit/df2a2f8ef73a78a43e0f490eb4fdb39ac67a8067))
* **auth:** protect the bootstrap administrator's platform role ([9da144c](https://github.com/go-taas/go-taas/commit/9da144cea04300885d88b4c952182caa3a2e5310))
* **console:** label project dialogs with display names ([77a732b](https://github.com/go-taas/go-taas/commit/77a732b8d0347c044f6cf8b134e9d2df41a588d2))
* **console:** report every user action in a dismissible toast ([88a9209](https://github.com/go-taas/go-taas/commit/88a92095b9eb1292f4de1136fa8688d58a85fa67))
* **tenancy:** allow users to join multiple organizations and projects ([f107b51](https://github.com/go-taas/go-taas/commit/f107b51bdec23f59b5a0afc236ade30c85f8421c))
* **web:** retire the admin profile page ([102f932](https://github.com/go-taas/go-taas/commit/102f932867c967c0ffcc025bdc4f787609a967a3))
* **web:** validate emails and explain account failures ([89a7319](https://github.com/go-taas/go-taas/commit/89a7319e2b7223d379d28693650048681f1d6206))

# [1.120.0](https://github.com/go-taas/go-taas/compare/v1.119.0...v1.120.0) (2026-11-18)


### Features

* **web:** add light theme toggle and animated console ([2a09fda](https://github.com/go-taas/go-taas/commit/2a09fda1db6ac573f5748e26567b7a78e30be2b2))

# [1.119.0](https://github.com/go-taas/go-taas/compare/v1.118.1...v1.119.0) (2026-11-18)


### Bug Fixes

* **vgpu:** make a shared-GPU service actually run on a HAMi slice ([1bcc932](https://github.com/go-taas/go-taas/commit/1bcc932e653528b2a2a211f487ca4f6b778913b3))


### Features

* **serve:** serve models through KServe and route by model ([62b5719](https://github.com/go-taas/go-taas/commit/62b5719b7a8720ad7f5e2b28be5198c0037710b8))

## [1.118.1](https://github.com/go-taas/go-taas/compare/v1.118.0...v1.118.1) (2026-11-09)


### Bug Fixes

* **infer:** keep a model routable when one of its services goes away ([faa7784](https://github.com/go-taas/go-taas/commit/faa7784ec6848b9f83f6023bc57f14f8a0732b83))

# [1.118.0](https://github.com/go-taas/go-taas/compare/v1.117.0...v1.118.0) (2026-11-09)


### Features

* **console:** carry the requirement-tier form design across every admin form ([8c293a2](https://github.com/go-taas/go-taas/commit/8c293a20b2f9f23dc9569f9d1007fd6a9643aaee))

# [1.117.0](https://github.com/go-taas/go-taas/compare/v1.116.0...v1.117.0) (2026-11-09)


### Features

* **console:** grade the create-service form by requirement and split it into blocks ([8fbeb9e](https://github.com/go-taas/go-taas/commit/8fbeb9e8006c306ef064c3e8d5e572c7df7d1016))

# [1.116.0](https://github.com/go-taas/go-taas/compare/v1.115.3...v1.116.0) (2026-11-09)


### Bug Fixes

* **controller:** explain a silent engine and yield to a newer change ([b3f57c9](https://github.com/go-taas/go-taas/commit/b3f57c91d5dd0a6264fc673aaa686dfad286e76c))


### Features

* **infer:** let the single-node topology shard inside its one pod ([745ee30](https://github.com/go-taas/go-taas/commit/745ee30bd1c60198580ceaa3b7d7ae33be3de4cf))

## [1.115.3](https://github.com/go-taas/go-taas/compare/v1.115.2...v1.115.3) (2026-11-09)


### Bug Fixes

* **web:** centre the capped content column on wide screens ([a020fab](https://github.com/go-taas/go-taas/commit/a020fabe6a4d4aaa6ced3212e119d2cfa7921ee3))

## [1.115.2](https://github.com/go-taas/go-taas/compare/v1.115.1...v1.115.2) (2026-11-09)


### Bug Fixes

* **infer:** refuse NCCL_IB_DISABLE on an RDMA service ([94908f5](https://github.com/go-taas/go-taas/commit/94908f512792724fb3ac44cf52077ccc65da35b1))

## [1.115.1](https://github.com/go-taas/go-taas/compare/v1.115.0...v1.115.1) (2026-11-09)


### Bug Fixes

* **helm:** render the RDMA device class from reused values too ([cd71d69](https://github.com/go-taas/go-taas/commit/cd71d69f4badff5196b320c1f17b7df75d4a454d))

# [1.115.0](https://github.com/go-taas/go-taas/compare/v1.114.0...v1.115.0) (2026-11-09)


### Features

* **infer:** request RDMA devices for inference pods through DRA ([edb46f0](https://github.com/go-taas/go-taas/commit/edb46f0766d373326698b4c1b1ddfb04f08b3a38))

# [1.114.0](https://github.com/go-taas/go-taas/compare/v1.113.3...v1.114.0) (2026-11-08)


### Features

* **infer:** support environment variables on every serving topology ([3d43a9a](https://github.com/go-taas/go-taas/commit/3d43a9a49909728b60c5e56f8f45eca6eb766ce8))

## [1.113.3](https://github.com/go-taas/go-taas/compare/v1.113.2...v1.113.3) (2026-11-08)


### Bug Fixes

* **infer:** converge teardown and free reused service names ([08facb2](https://github.com/go-taas/go-taas/commit/08facb25715f25b586257830ae896dec761e4987))

## [1.113.2](https://github.com/go-taas/go-taas/compare/v1.113.1...v1.113.2) (2026-11-08)


### Bug Fixes

* **infer:** detect CrashLoopBackOff as a terminal pod failure ([9cfcd9f](https://github.com/go-taas/go-taas/commit/9cfcd9f65f38b2836ec1d2f422baf59d34de7df2))

## [1.113.1](https://github.com/go-taas/go-taas/compare/v1.113.0...v1.113.1) (2026-11-08)


### Bug Fixes

* **infer:** reliable teardown, reusable names and single-node shm ([8d1a4ea](https://github.com/go-taas/go-taas/commit/8d1a4eaf4066c35e338133ae47181c85694cb5b4))

# [1.113.0](https://github.com/go-taas/go-taas/compare/v1.112.0...v1.113.0) (2026-11-07)


### Features

* **infer:** support editing and hot-updating engine startup parameters ([26874e4](https://github.com/go-taas/go-taas/commit/26874e4f782d72d4051658983924df27db6f964d))

# [1.112.0](https://github.com/go-taas/go-taas/compare/v1.111.0...v1.112.0) (2026-11-07)


### Features

* **infer:** add stop/start, pod-failure detection and resilient delete ([f4fe1ec](https://github.com/go-taas/go-taas/commit/f4fe1ec3f55f96215d76da08c9567f6311ad48c6))

# [1.111.0](https://github.com/go-taas/go-taas/compare/v1.110.1...v1.111.0) (2026-11-07)


### Features

* **image:** make image import asynchronous ([c49a75e](https://github.com/go-taas/go-taas/commit/c49a75e8a34451432b0d4dba21c9446e5af83ac9))

## [1.110.1](https://github.com/go-taas/go-taas/compare/v1.110.0...v1.110.1) (2026-11-06)


### Bug Fixes

* **config:** ship the documented retention, upload, cycle-reset and invitation keys ([a2064a7](https://github.com/go-taas/go-taas/commit/a2064a7da6ad522277935136c0cec308d74fa60b))

# [1.110.0](https://github.com/go-taas/go-taas/compare/v1.109.0...v1.110.0) (2026-11-06)


### Features

* **billing:** close the settlement-lag funds window ([49dc19e](https://github.com/go-taas/go-taas/commit/49dc19e5164ee8e91cfeda10f69fc01849192380))
* **billing:** enforce funds per scope and close the open questions ([882376f](https://github.com/go-taas/go-taas/commit/882376f0e794ba089e29d4ac7e553ee6d0c39623))

# [1.109.0](https://github.com/go-taas/go-taas/compare/v1.108.0...v1.109.0) (2026-11-05)


### Features

* **console,site:** drop bills from the platform nav and the site claim ([08ba377](https://github.com/go-taas/go-taas/commit/08ba37769d125ddb849b919cd4be7af0d8a8e8f1))

# [1.108.0](https://github.com/go-taas/go-taas/compare/v1.107.1...v1.108.0) (2026-11-04)


### Features

* **site:** dynamic, tech-forward landing page ([fa49c74](https://github.com/go-taas/go-taas/commit/fa49c74351da688a09a5045c72b1cde0272eaa5d))

## [1.107.1](https://github.com/go-taas/go-taas/compare/v1.107.0...v1.107.1) (2026-11-04)


### Bug Fixes

* **audit:** resolve membership and account resource labels ([03fbea9](https://github.com/go-taas/go-taas/commit/03fbea91df82a5e1df4f96c0f07e19813216d0a2))
* **audit:** stop sending composite membership ids to the uuid lookup ([93dfbf0](https://github.com/go-taas/go-taas/commit/93dfbf08460e0b5f11bf932ac03751b19b3d97f7))

# [1.107.0](https://github.com/go-taas/go-taas/compare/v1.106.0...v1.107.0) (2026-11-04)


### Features

* **audit:** readable audit rows and a populated source IP ([1d32a0f](https://github.com/go-taas/go-taas/commit/1d32a0fa611beb25dfce93da5ea409cda905ab68))

# [1.106.0](https://github.com/go-taas/go-taas/compare/v1.105.1...v1.106.0) (2026-11-04)


### Features

* **auth:** challenge platform-admin logins with an image CAPTCHA ([f5cca6c](https://github.com/go-taas/go-taas/commit/f5cca6ca93381df87943007077076e17828bc881))

## [1.105.1](https://github.com/go-taas/go-taas/compare/v1.105.0...v1.105.1) (2026-11-04)


### Bug Fixes

* **console:** use the single-brace placeholder in the row action label ([303dcba](https://github.com/go-taas/go-taas/commit/303dcba2fbda74d815e0983bb636fad61f954c60))

# [1.105.0](https://github.com/go-taas/go-taas/compare/v1.104.0...v1.105.0) (2026-11-03)


### Bug Fixes

* **billing,console:** report an unfunded tenant instead of failing the balance read ([3996f0f](https://github.com/go-taas/go-taas/commit/3996f0f5cf00ad625639c06a7a7ac0b3a1990461))
* **billing:** accrue sub-cent charges instead of rounding them away ([ee176d3](https://github.com/go-taas/go-taas/commit/ee176d3e3add66bce0317cc5703c06a0214667bd))
* **billing:** let a platform administrator read the ledger they just wrote ([be40bc8](https://github.com/go-taas/go-taas/commit/be40bc894d1135b3b3706d377ec40d3d268f5d52))
* **billing:** scope the balance read by header for a platform administrator ([13370d9](https://github.com/go-taas/go-taas/commit/13370d93b780d804eda5b3fbfbcdfebcb274f7bc))
* **console:** read the tenant balance on the admin binding ([48a94d9](https://github.com/go-taas/go-taas/commit/48a94d9770db66cccc7f431eb69cea80ae4f8301))
* **web:** report remaining budget on tiers that inherit their cap ([88c3872](https://github.com/go-taas/go-taas/commit/88c38726ce3f5f080a9fd9991e967029d538d6c7))


### Features

* **billing,tenancy,console:** close the prepaid and postpaid money loop ([a25fa1a](https://github.com/go-taas/go-taas/commit/a25fa1a9d5a5a0594ae18fcf2f1bcd2145eb9f6c))
* **billing:** name the administrator in the ledger listing ([a420b88](https://github.com/go-taas/go-taas/commit/a420b887a43bb6af264aed83edfb873019aa01b6))
* **console:** collapse every list page's row actions into one menu ([b954ea8](https://github.com/go-taas/go-taas/commit/b954ea851ee7cc3e780e425256e07e0252cd44fa))
* **console:** collapse row actions into a menu and drop the model id column ([f540f14](https://github.com/go-taas/go-taas/commit/f540f14f2f45ec93ae07d9ed180855694a46968a))
* **console:** show the shared balance on the member billing page ([e31b5f2](https://github.com/go-taas/go-taas/commit/e31b5f28d46ced27d0d9339c236c246d276b71b9))

# [1.104.0](https://github.com/go-taas/go-taas/compare/v1.103.0...v1.104.0) (2026-11-03)


### Features

* **auth:** let a platform administrator assign the role to another user ([0625e1a](https://github.com/go-taas/go-taas/commit/0625e1af4bc09808c1aab6e74d560caefc35df39))
* **console:** budget a project member from the admin project roster ([3b90287](https://github.com/go-taas/go-taas/commit/3b90287a06423e6967e60598babe6e2df6e0693d))
* **tenancy,billing:** enforce the project-member quota tier ([c429a75](https://github.com/go-taas/go-taas/commit/c429a7514056170433ff87f8a6462a0859426a30))

# [1.103.0](https://github.com/go-taas/go-taas/compare/v1.102.0...v1.103.0) (2026-11-03)


### Bug Fixes

* **auth:** match an API key's model scope against the name the data plane sends ([8b278c4](https://github.com/go-taas/go-taas/commit/8b278c4f695de3fd1c86e507beb94b8df245342f))
* **billing:** answer PRICE_NOT_FOUND when deleting an unknown price version ([ccf067d](https://github.com/go-taas/go-taas/commit/ccf067dac90af68503c616c13ab8a9f7541a3ce5))
* **billing:** keep sub-cent amounts so metered cost is not rounded to zero ([bae3bd6](https://github.com/go-taas/go-taas/commit/bae3bd6b1388a7628fc23490cf4faa19d2532383))
* **console,api:** isolate the no-org account, share only from the org console ([9aa71d4](https://github.com/go-taas/go-taas/commit/9aa71d4c10a75b80779f282c3e72e1b151f1c456))
* **console:** keep the usage axis readable and a one-day chart visible ([a740523](https://github.com/go-taas/go-taas/commit/a740523f496c117ded71dc40bef15d300df8b486))
* **console:** make the usage export actually download and the empty axis readable ([4a1b491](https://github.com/go-taas/go-taas/commit/4a1b491c9b6888bebce0609be9ab4d0e27730c54))
* **dataplane:** present the internal API's own token header from the router ([72c2c07](https://github.com/go-taas/go-taas/commit/72c2c073992d72918422b1fa3eb222a8427f50d5))
* **metering:** report the usage dashboard's currency from the charges ([c01612b](https://github.com/go-taas/go-taas/commit/c01612b651ba5f4173104b97f90c417419035c52))


### Features

* **console:** edit and delete model prices ([0831ca7](https://github.com/go-taas/go-taas/commit/0831ca7e4b21e99c558f67e12eca87c98a1d45be))
* **console:** rebuild the user usage page as a usage report ([09a5fb9](https://github.com/go-taas/go-taas/commit/09a5fb915349f81029db9194d4767bdc38cf5e4f))
* **dataplane:** serve provider-backed models on the chat endpoint ([e842cb4](https://github.com/go-taas/go-taas/commit/e842cb48b772b9e96136204ae9f805b20f953794))
* **metering:** filter the usage dashboard by model and API key, add lifetime cost ([04f11f6](https://github.com/go-taas/go-taas/commit/04f11f6cc761928daa91625f223e0be506fbdf6c))
* **quota,auth,billing,console:** drop the service-count quota, add key restore ([43f3783](https://github.com/go-taas/go-taas/commit/43f37833aea3fb97882f01e5a2d073899d6d9f81))

# [1.102.0](https://github.com/go-taas/go-taas/compare/v1.101.0...v1.102.0) (2026-11-02)


### Bug Fixes

* **helm:** give nginx a writable conf.d under the read-only root ([d879e9c](https://github.com/go-taas/go-taas/commit/d879e9c2c6c57d5722c1dcb7ba3421d84bef34e1))
* **helm:** tolerate a partial console values block ([a21d184](https://github.com/go-taas/go-taas/commit/a21d1842eb3918dad0456a4f63d6859a82267b09))


### Features

* **build,helm:** deploy the console separately and drop it from the server image ([b7cd4c1](https://github.com/go-taas/go-taas/commit/b7cd4c10b30c93985e5da44893b2e3c7ed686368))

# [1.101.0](https://github.com/go-taas/go-taas/compare/v1.100.3...v1.101.0) (2026-11-02)


### Bug Fixes

* **auth,tenancy,metering,billing:** propagate attribution and enforce personal caps ([1367738](https://github.com/go-taas/go-taas/commit/136773850ad68a49bb67835f1241fe70b8c0a388))
* **auth:** clear a key owner on transfer instead of reassigning ([22cd9ed](https://github.com/go-taas/go-taas/commit/22cd9ed925de2078a69b623aca3203bb69e826ef))
* **metering:** cast ownership columns before grouping ([cbf29be](https://github.com/go-taas/go-taas/commit/cbf29bebed02770f838e60353b033c3fca16ab9d))
* **tenancy:** answer 13306 for an unknown organization in the user quota RPCs ([2ede192](https://github.com/go-taas/go-taas/commit/2ede192d9981240c7b23ed5961735072b33d3762))


### Features

* **auth,tenancy,metering,billing:** own api keys by user with project and quotas ([64cbefe](https://github.com/go-taas/go-taas/commit/64cbefe1386deca991c9d167b8a61a42a8e55173))
* **console,docs:** manage personal api keys and user quotas ([4363efb](https://github.com/go-taas/go-taas/commit/4363efb15ef0cbe511819f1068a6739efa19104b))

## [1.100.3](https://github.com/go-taas/go-taas/compare/v1.100.2...v1.100.3) (2026-10-29)


### Bug Fixes

* **console:** keep the saved template selected in the deploy form ([8b37f11](https://github.com/go-taas/go-taas/commit/8b37f11bd8737d01880fd4dcec5ca6e2a2419219))
* **console:** name the display currency in the cost chart legend ([f8607db](https://github.com/go-taas/go-taas/commit/f8607db2b89459fd8b6d055efeb3a8c9c4b2b0be))

## [1.100.2](https://github.com/go-taas/go-taas/compare/v1.100.1...v1.100.2) (2026-10-29)


### Bug Fixes

* **infer:** reject a template that carries nothing ([d170ab9](https://github.com/go-taas/go-taas/commit/d170ab972b05511ad0d9b350685038b45f8a013e))

## [1.100.1](https://github.com/go-taas/go-taas/compare/v1.100.0...v1.100.1) (2026-10-29)


### Bug Fixes

* **tenancy:** refuse a duplicate join before moving the account ([6668f59](https://github.com/go-taas/go-taas/commit/6668f59fed515c0302e9d2f316bc19bc68d4d181))

# [1.100.0](https://github.com/go-taas/go-taas/compare/v1.99.0...v1.100.0) (2026-10-29)


### Features

* **billing,tenancy,infer,console:** price pickers, template save, currency sweep, org move ([331d81f](https://github.com/go-taas/go-taas/commit/331d81fe22b93e919d04c7f825aed7ac496df1f0))

# [1.99.0](https://github.com/go-taas/go-taas/compare/v1.98.0...v1.99.0) (2026-10-28)


### Features

* **model,infer,controller,console:** local model upload, per-pod resources, Volcano gangs ([47490a4](https://github.com/go-taas/go-taas/commit/47490a40d93e46e504d689bb0be1f5c4a99442cf))

# [1.98.0](https://github.com/go-taas/go-taas/compare/v1.97.0...v1.98.0) (2026-10-28)


### Bug Fixes

* **infer:** store a template's model id as text, not uuid ([3862631](https://github.com/go-taas/go-taas/commit/3862631fad0a15f045a66983c6f662a556c111ae))


### Features

* **infer,auth,metering,console:** parameter templates, playground key checks and usage fallback ([554e277](https://github.com/go-taas/go-taas/commit/554e277b8a6315cea2cb02e22d3483951a88e9b9))

# [1.97.0](https://github.com/go-taas/go-taas/compare/v1.96.1...v1.97.0) (2026-10-28)


### Bug Fixes

* **console:** drop the organization and project columns from the platform user list ([0ce53ed](https://github.com/go-taas/go-taas/commit/0ce53ed19d40e4c7220872beadee772d4efbe1d0))


### Features

* **runtime,infer,console:** display preferences, multi-machine serving and catalog polish ([2c3e0ee](https://github.com/go-taas/go-taas/commit/2c3e0eee32cb767469177dd417a91e68d596cc64))

## [1.96.1](https://github.com/go-taas/go-taas/compare/v1.96.0...v1.96.1) (2026-10-28)


### Bug Fixes

* **console:** read the project roster name-first ([50b3ea7](https://github.com/go-taas/go-taas/commit/50b3ea72efbe0efda98ce3f8b1d3f32da0edda5f))

# [1.96.0](https://github.com/go-taas/go-taas/compare/v1.95.0...v1.96.0) (2026-10-28)


### Bug Fixes

* **image:** never select an archive member by the form reference ([c40ac46](https://github.com/go-taas/go-taas/commit/c40ac4673eba4fd846026ee5d4722a6051497cc7))


### Features

* **tenancy,image,console:** roster pick-lists, image upload and console polish ([2f086be](https://github.com/go-taas/go-taas/commit/2f086be7105248aaa589eda2b8fdf597f764957f))

# [1.95.0](https://github.com/go-taas/go-taas/compare/v1.94.0...v1.95.0) (2026-10-28)


### Bug Fixes

* **console:** correct topology hints and the pod/device summary ([aa0f0fc](https://github.com/go-taas/go-taas/commit/aa0f0fc10b246cded2e9fa03ea8e012a89ed8581))
* **controller,console:** shard parallelism inside one pod and grant the storm RBAC ([7d03c12](https://github.com/go-taas/go-taas/commit/7d03c12e6448965d9b0afb1fe2670c8a65a49205))
* **controller:** give a parallel replica its own shared memory ([96a5d5b](https://github.com/go-taas/go-taas/commit/96a5d5b919f2fedcb0c31528c54b2a1824887266))


### Features

* **infer,controller,console:** stormservice topologies, aibrix autoscaler and registry visibility ([d159525](https://github.com/go-taas/go-taas/commit/d159525354c364c7065230ffc9002d34b8bd6eb5))

# [1.94.0](https://github.com/go-taas/go-taas/compare/v1.93.1...v1.94.0) (2026-10-28)


### Features

* **tenancy,image,console:** member quotas, project delete, fleet-driven catalogs ([5ad5805](https://github.com/go-taas/go-taas/commit/5ad58054c4a3ea333b90069588a8553f4ed5b8a6))

## [1.93.1](https://github.com/go-taas/go-taas/compare/v1.93.0...v1.93.1) (2026-10-28)


### Bug Fixes

* **infer:** accept the queued and starting reports from the controller ([65f6fb2](https://github.com/go-taas/go-taas/commit/65f6fb274f518d8094b91b83693c9413be297293))

# [1.93.0](https://github.com/go-taas/go-taas/compare/v1.92.1...v1.93.0) (2026-10-28)


### Features

* **infer,console:** truthful service states, engine parameters and an inline create form ([d4b2d94](https://github.com/go-taas/go-taas/commit/d4b2d94f86fabf59ef2e3823ab5f064814ced380))

## [1.92.1](https://github.com/go-taas/go-taas/compare/v1.92.0...v1.92.1) (2026-10-28)


### Bug Fixes

* **console:** name organizations in the user console switcher ([295393b](https://github.com/go-taas/go-taas/commit/295393bdcb8dc79ff33d628dab7d4e58fe0966b4))

# [1.92.0](https://github.com/go-taas/go-taas/compare/v1.91.3...v1.92.0) (2026-10-28)


### Bug Fixes

* **console,tenancy:** repair the model back link, the download bar and the user directories ([76f0e09](https://github.com/go-taas/go-taas/commit/76f0e092c9dff1b72bc454ebab435be9d644288f))
* **console:** restart the resend countdown when the address changes ([c5acd34](https://github.com/go-taas/go-taas/commit/c5acd34ab800a0f7f446da9f050e1de6813f9f52))


### Features

* **console,auth:** name organizations in member copy, count down code resends ([dbbbd90](https://github.com/go-taas/go-taas/commit/dbbbd90314b6c553d980278c675c70400ee922e6))

## [1.91.3](https://github.com/go-taas/go-taas/compare/v1.91.2...v1.91.3) (2026-10-28)


### Bug Fixes

* **console:** let the session decide the organization context ([b424b95](https://github.com/go-taas/go-taas/commit/b424b95160ec6708683cde3ea1c7b417fc4b472c))

## [1.91.2](https://github.com/go-taas/go-taas/compare/v1.91.1...v1.91.2) (2026-10-28)


### Bug Fixes

* **console,server:** keep the platform console free of an organization selector ([4074b55](https://github.com/go-taas/go-taas/commit/4074b55799e3fcbe321b29143785a1889274ee34))

## [1.91.1](https://github.com/go-taas/go-taas/compare/v1.91.0...v1.91.1) (2026-10-27)


### Bug Fixes

* **model:** keep weights another model still references when deleting ([400fb35](https://github.com/go-taas/go-taas/commit/400fb358e763defc422bbe467027b21fdbd689cf))

# [1.91.0](https://github.com/go-taas/go-taas/compare/v1.90.0...v1.91.0) (2026-10-27)


### Features

* **auth,model,console:** platform identity without a default organization ([ba5b0e1](https://github.com/go-taas/go-taas/commit/ba5b0e1f5b1e10286bee46a12fa1bb1324653b4e))

# [1.90.0](https://github.com/go-taas/go-taas/compare/v1.89.0...v1.90.0) (2026-10-27)


### Features

* **console:** create organization projects without choosing an organization ([b665724](https://github.com/go-taas/go-taas/commit/b6657246a76cbb4e097be3c9c370acbd636cb15d))

# [1.89.0](https://github.com/go-taas/go-taas/compare/v1.88.0...v1.89.0) (2026-10-27)


### Bug Fixes

* **console:** word the organization delete warning for platform resources ([a5d9b9b](https://github.com/go-taas/go-taas/commit/a5d9b9b7e3dff8a73bab11f9a230967bf7fc6475))
* **notifications:** let a platform administrator read their notifications ([f15703b](https://github.com/go-taas/go-taas/commit/f15703bb64b2beb1d594a8790543c4359907b0b9))


### Features

* **tenancy,auth,console:** make the serving fleet platform-owned and show real affiliations ([e5a4db8](https://github.com/go-taas/go-taas/commit/e5a4db82e02ccbd244648954adf7abe0883eaa90))

# [1.88.0](https://github.com/go-taas/go-taas/compare/v1.87.1...v1.88.0) (2026-10-27)


### Bug Fixes

* **cluster:** populate cluster detail nodes and workloads ([4ae9f17](https://github.com/go-taas/go-taas/commit/4ae9f178c5a97f1e1dd13b2fd0feb1955fb965b6)), closes [#40](https://github.com/go-taas/go-taas/issues/40)
* **cluster:** share the projection cache between service and consumer ([25bb91b](https://github.com/go-taas/go-taas/commit/25bb91b8954ea151393aa3db77761b7f817e67b4))
* **console:** hide the org picker in the org-scoped console ([eefebbb](https://github.com/go-taas/go-taas/commit/eefebbb4045605c29b312a3285db6ecb574cba47))
* **console:** raise text and icon contrast across hover states ([85e60b8](https://github.com/go-taas/go-taas/commit/85e60b8a8c41266e589d1a8644ab82cd465a0ca5))
* **console:** render the admin scope chooser at /admin ([763d50a](https://github.com/go-taas/go-taas/commit/763d50a92128246c5815dc88ce9e8a41306b3885))
* **console:** scope the admin notification bell to the admin scope organization ([7a45f71](https://github.com/go-taas/go-taas/commit/7a45f71770246e8d8edcd41509b8d328c84a2e84))
* **console:** size the topbar bell and language icons explicitly ([7e502c2](https://github.com/go-taas/go-taas/commit/7e502c2e465cbaee91da2cf11c044ed0726d21e7))
* **console:** use the light-background logo on the white topbar ([58fb467](https://github.com/go-taas/go-taas/commit/58fb4679dece4b09c66c90f195aa831782c1c350)), closes [#42CDD0](https://github.com/go-taas/go-taas/issues/42CDD0) [#FF896](https://github.com/go-taas/go-taas/issues/FF896)
* **profile:** serve the email-code endpoint on the admin surface ([3de6126](https://github.com/go-taas/go-taas/commit/3de612625af0d886e0f5360d9e264ed72e4d2c68))
* **tenancy:** cast the uuid service id when clearing resource metrics ([d4d94bc](https://github.com/go-taas/go-taas/commit/d4d94bc572db96df471b796b55618455885dbfa3))
* **tenancy:** key the evaluation-run cascade on run_id ([3d911e9](https://github.com/go-taas/go-taas/commit/3d911e9bac58d0947afda5e40f3afcc95fed67f8))


### Features

* **billing:** support multi-currency pricing and icon language switcher ([358605f](https://github.com/go-taas/go-taas/commit/358605f53f485dd391cefe745ec5eb3de1a84e05))
* **console:** set the page title to Go TaaS and add the logo favicon ([af6c3cc](https://github.com/go-taas/go-taas/commit/af6c3cc58b03cf643d82a88e84f007093feedbbc))
* **console:** uuid-first org/project pages, org delete and verified email edit ([32f8d66](https://github.com/go-taas/go-taas/commit/32f8d662fe622d7b4590f69880c686d64ce8958f))
* **tenancy,console:** force delete an organization and protect the platform org ([ee23fc8](https://github.com/go-taas/go-taas/commit/ee23fc81115fd6fe60b8c180ebae77a74077473c))
* **tenancy,console:** let a platform administrator manage any organization roster ([7802b16](https://github.com/go-taas/go-taas/commit/7802b161bb9b4d5414942614d44c6d7c54b040dd))
* **tenancy,console:** uuid ids, org deletion and verified email change ([8e2024f](https://github.com/go-taas/go-taas/commit/8e2024feb7c4b1cc3b2396809d9031fe64e76e4a))
* **tenancy:** add admin scopes and joinable-target lists ([ca237c2](https://github.com/go-taas/go-taas/commit/ca237c22a490ba96aea5a52818a66da0fc268236))
* **tenancy:** add admin-surface bindings for scope and joinable lists ([5f4f34c](https://github.com/go-taas/go-taas/commit/5f4f34c8dc0f35ba030dce412910e51933124465))
* **tenancy:** gate organization and project writes by role ([e3ff0eb](https://github.com/go-taas/go-taas/commit/e3ff0ebd442566db96c5a7d7f31f608a20d58529))

## [1.87.1](https://github.com/go-taas/go-taas/compare/v1.87.0...v1.87.1) (2026-10-26)


### Bug Fixes

* **accelerator:** report real allocation, real driver versions and real health ([1b81abe](https://github.com/go-taas/go-taas/commit/1b81abe3a98652a79a87563286e358fffb1d1e1f))

# [1.87.0](https://github.com/go-taas/go-taas/compare/v1.86.0...v1.87.0) (2026-10-25)


### Features

* **gateway:** give the data plane its own gateway ([c2b5dcf](https://github.com/go-taas/go-taas/commit/c2b5dcfdf22a2c09763dd49300a2d37ecfb8b465))

# [1.86.0](https://github.com/go-taas/go-taas/compare/v1.85.0...v1.86.0) (2026-10-25)


### Bug Fixes

* **model:** accept the served model name in model authorization ([0cd132f](https://github.com/go-taas/go-taas/commit/0cd132f1befb75bdd3aa83c26eb0388642db94ce))
* **mq:** give each consumer its own queue so no event is split away ([60fa135](https://github.com/go-taas/go-taas/commit/60fa1354e4913933cfe7bfe0cb7e7f2c2009bc89))


### Features

* **gateway:** ask the engine for usage on a streamed response ([39a8ab3](https://github.com/go-taas/go-taas/commit/39a8ab3f15df25b541d0fadc9722f4a7ef5dab54))

# [1.85.0](https://github.com/go-taas/go-taas/compare/v1.84.1...v1.85.0) (2026-10-25)


### Features

* **gateway:** add the internal API the data-plane plugin calls ([fdbad7b](https://github.com/go-taas/go-taas/commit/fdbad7b888cc97f474bc85c260eea0b093c6a144))
* **gateway:** add the Wasm plugin that authenticates and meters inference ([4d037fc](https://github.com/go-taas/go-taas/commit/4d037fc2a72841401e9cf11c3a387a895b6d8b5e))

## [1.84.1](https://github.com/go-taas/go-taas/compare/v1.84.0...v1.84.1) (2026-10-25)


### Bug Fixes

* **console:** tighten the chart's axis steps so memory is not half empty ([3df3779](https://github.com/go-taas/go-taas/commit/3df37797d39f99b42a5ed1b45b0f91b2826e7f55))
* **metrics:** derive card capacity from used + free, and deflake a MQ test ([a4131c2](https://github.com/go-taas/go-taas/commit/a4131c23d08c4f5c21a9f601d9a2ad8e8d000250))
* **metrics:** reject non-finite prometheus samples so NaN never reaches the API ([7a25bd5](https://github.com/go-taas/go-taas/commit/7a25bd513ea6ae707ff9f56b8de4e6d4f0979d92))

# [1.84.0](https://github.com/go-taas/go-taas/compare/v1.83.0...v1.84.0) (2026-10-25)


### Bug Fixes

* **console:** scale the metrics axis to the data and fix the replica GPU cell ([b494243](https://github.com/go-taas/go-taas/commit/b4942430e062617b6f898cc6cadab037218f2e20))
* **helm:** default the inference PodMonitor values when they are absent ([cd94b93](https://github.com/go-taas/go-taas/commit/cd94b93158c2f554245eb0c9b1bf132ab369002e))


### Features

* **metrics:** add GPU memory and the engine's own latency telemetry ([962c4bb](https://github.com/go-taas/go-taas/commit/962c4bb76b48372f2732d10ebe565e2aa19a4409))

# [1.83.0](https://github.com/go-taas/go-taas/compare/v1.82.0...v1.83.0) (2026-10-25)


### Bug Fixes

* **metrics:** scope the PromQL queries to the real inference namespace ([f4df7d0](https://github.com/go-taas/go-taas/commit/f4df7d0b879e5c87da93b9683151862e5c186584))
* **metrics:** send the rate window in a form PromQL accepts ([2532ade](https://github.com/go-taas/go-taas/commit/2532ade5ffbfcef1da3092cd901f958129838aed))


### Features

* **metrics:** read service metrics from Prometheus and fix GPU availability ([76628dc](https://github.com/go-taas/go-taas/commit/76628dc579ea1917e0166ba0fb5a3fc8e126b170))

# [1.82.0](https://github.com/go-taas/go-taas/compare/v1.81.3...v1.82.0) (2026-10-25)


### Bug Fixes

* **controller:** retry the database at startup so metrics survive a rollout ([4d6736f](https://github.com/go-taas/go-taas/commit/4d6736f18265a001608a43dae670c4ecdf655cb6))


### Features

* **infer:** enforce the service access policy where the platform is the caller ([f903638](https://github.com/go-taas/go-taas/commit/f9036380f261a19b0d3628e7e8681e30f5b08ab7))
* **infer:** make inference services platform assets with an access policy ([5addf8b](https://github.com/go-taas/go-taas/commit/5addf8bfb642d0a56a130f475c92bcee1887736e))

## [1.81.3](https://github.com/go-taas/go-taas/compare/v1.81.2...v1.81.3) (2026-10-25)


### Bug Fixes

* **console:** put the avatar on the left of the account block ([7b5dccc](https://github.com/go-taas/go-taas/commit/7b5dccc9cb15e4c78dc90c5be4e262bbd2714503))

## [1.81.2](https://github.com/go-taas/go-taas/compare/v1.81.1...v1.81.2) (2026-10-25)


### Bug Fixes

* **console:** pin the account block to the sidebar bottom and enrich it ([5880b83](https://github.com/go-taas/go-taas/commit/5880b830a650ffc44773670dd657513d710ea100))
* **console:** stop the settings summary from clipping its URLs ([92eeb16](https://github.com/go-taas/go-taas/commit/92eeb160076953840aaca4345e485159d4d70bcb))

## [1.81.1](https://github.com/go-taas/go-taas/compare/v1.81.0...v1.81.1) (2026-10-25)


### Bug Fixes

* **runtime:** make the saved inference hostname actually publish the gateway ([64e9ffd](https://github.com/go-taas/go-taas/commit/64e9ffdcb8176f7485d853fedc3474e1c7245349))

# [1.81.0](https://github.com/go-taas/go-taas/compare/v1.80.0...v1.81.0) (2026-10-25)


### Bug Fixes

* **console:** treat a wrong-console session as "sign in as admin" ([0506321](https://github.com/go-taas/go-taas/commit/0506321e56a3b454f0f61546fa8a90774c30608a))
* **runtime:** show the actor's display name on the platform settings page ([2f21bf6](https://github.com/go-taas/go-taas/commit/2f21bf6248af5b5e23dd01cc202e342bbc24d23d))


### Features

* separate the control and data planes, with a configurable inference hostname ([b9f5eb6](https://github.com/go-taas/go-taas/commit/b9f5eb6587f2ed3084c6e5101f7507abc8b73427))

# [1.80.0](https://github.com/go-taas/go-taas/compare/v1.79.2...v1.80.0) (2026-10-25)


### Features

* **infer:** make the playground test request actually call the model ([69a890f](https://github.com/go-taas/go-taas/commit/69a890f3b87f5fabeba372d4da220b8d4158dc6b))

## [1.79.2](https://github.com/go-taas/go-taas/compare/v1.79.1...v1.79.2) (2026-10-25)


### Bug Fixes

* **controller:** make deployed models routable through the serving gateway ([353fe78](https://github.com/go-taas/go-taas/commit/353fe787216d5d08b75ffab7e6ab719c90694d81))

## [1.79.1](https://github.com/go-taas/go-taas/compare/v1.79.0...v1.79.1) (2026-10-25)


### Bug Fixes

* **console:** use the served model name in the quickstart snippet ([bdfcfd9](https://github.com/go-taas/go-taas/commit/bdfcfd9207f5842ee292acf400050611061e891d))
* **infer:** derive the quickstart endpoint instead of failing with 500 ([3424d0a](https://github.com/go-taas/go-taas/commit/3424d0a2d82593c5f61f8b74656e81efd6dedf36))
* **k8s:** omit the default :80 from the discovered gateway URL ([31b9730](https://github.com/go-taas/go-taas/commit/31b9730a3f279ecb4e8e109126b0949c07f36762))

# [1.79.0](https://github.com/go-taas/go-taas/compare/v1.78.2...v1.79.0) (2026-10-25)


### Bug Fixes

* **console:** drop organization wording from the deploy form ([ef68496](https://github.com/go-taas/go-taas/commit/ef684963d0650b89d1aac8e0367bdd0f98edd480))
* **console:** show a loading state instead of an empty audit log ([de316ab](https://github.com/go-taas/go-taas/commit/de316ab5b9767c0ce066358602b6ec2e19be3694))


### Features

* **console:** platform-wide operator surface, no organization switcher ([7bcf4b5](https://github.com/go-taas/go-taas/commit/7bcf4b5a7e2ab312bdde56c189f47180aabedb98))
* **console:** resolve proto enum names and add audit organization filter ([2bfe17d](https://github.com/go-taas/go-taas/commit/2bfe17d90a5a14441f3d436a0bcf7469f2245fdb))

## [1.78.2](https://github.com/go-taas/go-taas/compare/v1.78.1...v1.78.2) (2026-10-25)


### Bug Fixes

* **console:** only suggest in-fleet card types in the deploy form ([7999dc6](https://github.com/go-taas/go-taas/commit/7999dc60004c803ba3023ecb69ca29706a333072))
* **inventory:** report the card model as the card type, not "gpu" ([2d2fbc2](https://github.com/go-taas/go-taas/commit/2d2fbc2d2aad1bff1a405be92b8173594358a790))

## [1.78.1](https://github.com/go-taas/go-taas/compare/v1.78.0...v1.78.1) (2026-10-25)


### Bug Fixes

* **console:** normalize the autoscaling state enum and translate On/Off ([6afdffe](https://github.com/go-taas/go-taas/commit/6afdffe9612f223b5174be61295f07c3340c6ca5))
* **console:** translate the deploy dialog's remaining English strings ([5c4dda3](https://github.com/go-taas/go-taas/commit/5c4dda3683035397c9292070ca798e1508ee9d97))
* **controller:** bound the deploy readiness wait and stop queue stalls ([bfcc223](https://github.com/go-taas/go-taas/commit/bfcc223ccc86087ff351ece9338b077d6707e418))
* **controller:** pin the accelerator label the nodes actually carry ([42bb087](https://github.com/go-taas/go-taas/commit/42bb087a5f2468a6a69831567c3a32cafbe8ffa0))
* **infer:** don't reject a deploy whose optional card type is empty ([d98c642](https://github.com/go-taas/go-taas/commit/d98c642689ac916017ca2ead932181d4438e8492))
* **mq:** bound the consumer's unacked window ([b671f8b](https://github.com/go-taas/go-taas/commit/b671f8b1ec18168ab04fb47f892fd7eb79f65a47))

# [1.78.0](https://github.com/go-taas/go-taas/compare/v1.77.0...v1.78.0) (2026-10-25)


### Bug Fixes

* **cluster:** store only selector-worthy accelerator labels ([1e6b3ef](https://github.com/go-taas/go-taas/commit/1e6b3efb612b0092a937ad9a51f1ba00d84e72db))
* **console:** localize the cluster filters and accelerator vendor banner ([2edf4b5](https://github.com/go-taas/go-taas/commit/2edf4b5fa6c60228da133e4420d521764a196549))
* **console:** localize the remaining enum filter options ([ff1cb1f](https://github.com/go-taas/go-taas/commit/ff1cb1fb6be963309a2e1c6e75d47fc04a4cfe74))
* **console:** localize the users state filter options ([1385ad9](https://github.com/go-taas/go-taas/commit/1385ad918d072111541246c1f24026f100ca0720))
* **console:** say 词元 in the usage subtitle ([c480a6b](https://github.com/go-taas/go-taas/commit/c480a6be0fcbc6ff8f9236d394c4944ca15a7b16))
* **console:** translate the usage card's in/out token sub-label ([eab9414](https://github.com/go-taas/go-taas/commit/eab9414a0abfe861d0b519254382e6fb44004553))
* **controller:** bound the image-warmup wait and report the pull reason ([2b38cd1](https://github.com/go-taas/go-taas/commit/2b38cd158865d9ed68e6bd80fb16b2496cafbdaf))
* **controller:** stop redelivering a warmup that already failed ([88a9cdd](https://github.com/go-taas/go-taas/commit/88a9cdd3c71e874eae567443bfec84e9843a5778))
* **helm:** default the server RBAC toggle when old values lack it ([964a075](https://github.com/go-taas/go-taas/commit/964a075fe14f3d6c1accaf3a490a953eef1ec430))
* **image:** fail warmup tasks a restart left active ([4257cb0](https://github.com/go-taas/go-taas/commit/4257cb0fa358287d8c6a5930d5ad9a83d8be8e81))


### Features

* **model:** show the grantor's display name in the grant list ([a00408e](https://github.com/go-taas/go-taas/commit/a00408e037ff3d1e0fd4cd477b2caea8b107728f))
* people-not-UUID rosters, local cluster discovery, honest i18n ([65f6ae5](https://github.com/go-taas/go-taas/commit/65f6ae5258707af4b5f8079c376a05202851a9b4))

# [1.77.0](https://github.com/go-taas/go-taas/compare/v1.76.0...v1.77.0) (2026-10-25)


### Bug Fixes

* **console:** add the missing model downloads nav label and 90-day range ([2a468b1](https://github.com/go-taas/go-taas/commit/2a468b17e5e9dc95ab0fbb3a1ffad35d2d5ee35d))
* **console:** cap hub id and model name columns in the download table ([b464da7](https://github.com/go-taas/go-taas/commit/b464da7097c6c67253927adee64a46943901809a))
* **console:** keep download state badges on one line ([49f7a44](https://github.com/go-taas/go-taas/commit/49f7a44eefc988dd5828a7b6ff05639c6306304f))
* **console:** scroll the download table inside its panel ([dafae52](https://github.com/go-taas/go-taas/commit/dafae52babf516bca138848a209b4a9cf49ca91b))
* **console:** wrap long download failure messages inside the table cell ([ba6aecf](https://github.com/go-taas/go-taas/commit/ba6aecfbc395a57baffb9dbd1a157c5beb9e09d9))


### Features

* **auth:** ship without Keycloak, seed the local admin by default ([84f1ab1](https://github.com/go-taas/go-taas/commit/84f1ab18af16b5183225a28995f09ea3a1d2539b))
* **console:** model downloads page, hub model id, full i18n pass ([6fc2790](https://github.com/go-taas/go-taas/commit/6fc2790178a766dd93af929855c5a85aaaadb93d))
* **model:** globally unique hub model id and background hub downloads ([0c5b44d](https://github.com/go-taas/go-taas/commit/0c5b44d538d3fa6b40db8be7da59bbbf8c5f0bcb))

# [1.76.0](https://github.com/go-taas/go-taas/compare/v1.75.0...v1.76.0) (2026-10-24)


### Bug Fixes

* **console:** darken inactive topbar tabs for reliable contrast ([82cb14b](https://github.com/go-taas/go-taas/commit/82cb14beb38990a21db8f6fecbe4190bb5ed0f7b))
* **console:** raise contrast for language switch, active nav, disabled buttons ([b5df22b](https://github.com/go-taas/go-taas/commit/b5df22be281c73bd7de4e7d35b3e8176a52b9617))


### Features

* **console:** professional tech palette, contrast fixes, vendor inference ([0c421f0](https://github.com/go-taas/go-taas/commit/0c421f0b7e63eb33b5a8c32d23f50966e5325513))

# [1.75.0](https://github.com/go-taas/go-taas/compare/v1.74.0...v1.75.0) (2026-10-24)


### Bug Fixes

* **auth:** return the session realm from local login ([015b0fc](https://github.com/go-taas/go-taas/commit/015b0fcee8e9e314310a5965b8ed4acbd67db1b4))
* **console:** correct provider status i18n keys and translate pagination ([cadc0f4](https://github.com/go-taas/go-taas/commit/cadc0f44d3a775ba6e1f91f43e3d908c95b59a16))


### Features

* **console:** unify login page, exempt admin from email code, translate UI ([44c9219](https://github.com/go-taas/go-taas/commit/44c9219a5cbb73858414e5397cfd83a0dfac67d8))

# [1.74.0](https://github.com/go-taas/go-taas/compare/v1.73.0...v1.74.0) (2026-10-24)


### Features

* **helm:** expose the seeded admin password as a chart value ([52b5f89](https://github.com/go-taas/go-taas/commit/52b5f8964293a3a787b18c304815e7eef07b70dc))

# [1.73.0](https://github.com/go-taas/go-taas/compare/v1.72.0...v1.73.0) (2026-10-24)


### Bug Fixes

* **auth:** exempt platform admins from login email verification ([0e6c1d2](https://github.com/go-taas/go-taas/commit/0e6c1d2145a90bccaed81b27c3548f9de6965518))


### Features

* **auth:** seed a local admin account and enforce a password policy ([2a8e107](https://github.com/go-taas/go-taas/commit/2a8e1078ac550cfde6b14171165d75f1508b35b1))

# [1.72.0](https://github.com/go-taas/go-taas/compare/v1.71.0...v1.72.0) (2026-10-24)


### Bug Fixes

* **console:** load the avatar on the admin surface and add admin profile ([59a6685](https://github.com/go-taas/go-taas/commit/59a66851d9f1e5f6c41f4bc65a33c78f3138ab9e))


### Features

* **console:** redesign profile page and show real avatar everywhere ([17a2993](https://github.com/go-taas/go-taas/commit/17a29933e38b86be73279098376c81e004960f9b))

# [1.71.0](https://github.com/go-taas/go-taas/compare/v1.70.0...v1.71.0) (2026-10-24)


### Features

* **tenancy:** add join requests, project quotas and scoped admin roles ([ba928b7](https://github.com/go-taas/go-taas/commit/ba928b7e78972e9ca6ec33205f77b8c6679d1a8a))

# [1.70.0](https://github.com/go-taas/go-taas/compare/v1.69.0...v1.70.0) (2026-10-24)


### Features

* **models,auth:** add model hub download UI and user deletion ([695b8ae](https://github.com/go-taas/go-taas/commit/695b8ae63c5d520f10c02c41abd1cc3832658a57))

# [1.69.0](https://github.com/go-taas/go-taas/compare/v1.68.1...v1.69.0) (2026-10-24)


### Features

* **auth:** add user profile and harden local account flows ([eb01bb6](https://github.com/go-taas/go-taas/commit/eb01bb651a0d1c9e24a7407ad324b08461b69b69))

## [1.68.1](https://github.com/go-taas/go-taas/compare/v1.68.0...v1.68.1) (2026-10-24)


### Bug Fixes

* **auth:** support implicit TLS SMTP on port 465 ([0f90593](https://github.com/go-taas/go-taas/commit/0f90593f2b57c698f411057079b2a830cbf7c49c))

# [1.68.0](https://github.com/go-taas/go-taas/compare/v1.67.0...v1.68.0) (2026-10-24)


### Features

* **auth:** add email verification codes for local accounts ([b6874ba](https://github.com/go-taas/go-taas/commit/b6874ba48a799a29985f5a8fdf83fc97c3f1bd6e))

# [1.67.0](https://github.com/go-taas/go-taas/compare/v1.66.2...v1.67.0) (2026-10-24)


### Features

* **auth:** add local account registration and login ([2ad316a](https://github.com/go-taas/go-taas/commit/2ad316add9237dfc18c7ad3f3a25badc42508673))

## [1.66.2](https://github.com/go-taas/go-taas/compare/v1.66.1...v1.66.2) (2026-10-24)


### Bug Fixes

* **auth:** route password-less SSO providers to redirect flow ([64b37d5](https://github.com/go-taas/go-taas/commit/64b37d5cdd8a4c6fc867e471fbe88890e95281b9))

## [1.66.1](https://github.com/go-taas/go-taas/compare/v1.66.0...v1.66.1) (2026-10-24)


### Bug Fixes

* **tenancy:** resolve username when adding a member ([2e54049](https://github.com/go-taas/go-taas/commit/2e540491da2d9de9f9805ae190758968ef16e688))

# [1.66.0](https://github.com/go-taas/go-taas/compare/v1.65.2...v1.66.0) (2026-10-24)


### Features

* **auth:** add user directory with lifecycle control ([58e930e](https://github.com/go-taas/go-taas/commit/58e930ec8b25727e227a56e3c4dce735331ecfec))
* **tenancy:** add project member management ([27aeb1a](https://github.com/go-taas/go-taas/commit/27aeb1a8f02685e985dc59a21a8a93bc3de77fb7))
* **tenancy:** add user-surface my organizations and projects ([78a1099](https://github.com/go-taas/go-taas/commit/78a10991f8b387a7d9a97399bf6ba55ebc91e072))

## [1.65.2](https://github.com/go-taas/go-taas/compare/v1.65.1...v1.65.2) (2026-10-24)


### Bug Fixes

* **console:** stop the blank page when the console redirects to login ([d1e441d](https://github.com/go-taas/go-taas/commit/d1e441da5769efb7f89eb5522b53bfbd9cd60e82))

## [1.65.1](https://github.com/go-taas/go-taas/compare/v1.65.0...v1.65.1) (2026-10-23)


### Bug Fixes

* **console:** polish account card and unify form controls ([9058cc4](https://github.com/go-taas/go-taas/commit/9058cc429c3fbaa22f4fbe88e1a300b0c2b6b68b))

# [1.65.0](https://github.com/go-taas/go-taas/compare/v1.64.0...v1.65.0) (2026-10-23)


### Features

* **console:** Aurora redesign with category navigation ([20b7139](https://github.com/go-taas/go-taas/commit/20b7139187134a53c5fa25b5292e943c74fe43de))

# [1.64.0](https://github.com/go-taas/go-taas/compare/v1.63.0...v1.64.0) (2026-10-23)


### Features

* **helm:** bundle Keycloak as a default dependency ([091c8a1](https://github.com/go-taas/go-taas/commit/091c8a1d336f9eeb0c54661a4815a420675de954))

# [1.63.0](https://github.com/go-taas/go-taas/compare/v1.62.2...v1.63.0) (2026-10-22)


### Features

* **labels:** move platform label prefixes to go-taas.com ([33bd5db](https://github.com/go-taas/go-taas/commit/33bd5dbad85602f8205ff63cc0d310a7573eeaa1))

## [1.62.2](https://github.com/go-taas/go-taas/compare/v1.62.1...v1.62.2) (2026-10-21)


### Bug Fixes

* **fault:** shorten accelerator device-plugin root cause to fit varchar(32) ([f82f5eb](https://github.com/go-taas/go-taas/commit/f82f5eb2663740a404cfeec98a4ee7549fef0f48))

## [1.62.1](https://github.com/go-taas/go-taas/compare/v1.62.0...v1.62.1) (2026-10-21)


### Bug Fixes

* **e2e:** publish seeds with bare subject routing key ([134e5ed](https://github.com/go-taas/go-taas/commit/134e5edf6ed9fde01221d98469d2030925a0b337))

# [1.62.0](https://github.com/go-taas/go-taas/compare/v1.61.0...v1.62.0) (2026-10-21)


### Features

* **mq:** add RabbitMQ client and replace NATS driver ([ae0d06f](https://github.com/go-taas/go-taas/commit/ae0d06fecc97b0bd067ba81ed4c6c306ed06e724))

# [1.61.0](https://github.com/go-taas/go-taas/compare/v1.60.0...v1.61.0) (2026-10-20)


### Bug Fixes

* **e2e:** satisfy revive deep-exit rule in fault seed helper ([38b46ea](https://github.com/go-taas/go-taas/commit/38b46ea1a5af5bce675604b321f8c0ca4fab2d87))
* **fault:** map malformed incident ids to not-found business code ([798daeb](https://github.com/go-taas/go-taas/commit/798daeb1bbd44a2eec9b1ae9b93f101c6e6950cc))
* **vgpu:** map malformed pool ids to not-found business code ([70d6345](https://github.com/go-taas/go-taas/commit/70d634575e4101fe8da37a5fd1208d2a9e001dbe))
* **web:** call admin-surface endpoints from admin pages ([d1c003e](https://github.com/go-taas/go-taas/commit/d1c003ee58eaae3e7f385893b2c046b7003b3096))
* **web:** read ApiError code for permission-denied states ([7f17f51](https://github.com/go-taas/go-taas/commit/7f17f511d135094971984d0a503cc182915a3c66))


### Features

* **infer:** add admin-surface service status rpc and uuid guard ([e373dff](https://github.com/go-taas/go-taas/commit/e373dff65390514932f94159511eaa2571b1545e)), closes [#53](https://github.com/go-taas/go-taas/issues/53)

# [1.60.0](https://github.com/go-taas/go-taas/compare/v1.59.0...v1.60.0) (2026-10-19)


### Features

* **fault:** fault diagnosis and automatic fault tolerance (row 53) ([bdb45f8](https://github.com/go-taas/go-taas/commit/bdb45f8b50bea8af3692feb57d02f05bcaff4f28))
* **web:** fault diagnosis admin pages and tenant status banner ([4752e8e](https://github.com/go-taas/go-taas/commit/4752e8ebd040515806104d20b63dd9766e46a807))

# [1.59.0](https://github.com/go-taas/go-taas/compare/v1.58.0...v1.59.0) (2026-10-19)


### Features

* **web:** vGPU slicing-pool admin pages and shared-GPU deploy ([76caf4e](https://github.com/go-taas/go-taas/commit/76caf4ee8ed39c6f46de3e05a633db9478ab7e7f))

# [1.58.0](https://github.com/go-taas/go-taas/compare/v1.57.2...v1.58.0) (2026-10-19)


### Features

* **vgpu:** HAMI-based vGPU slicing pool (row 52) ([f174584](https://github.com/go-taas/go-taas/commit/f17458492944c9b7deb64f2fa30e23eef9db181b))

## [1.57.2](https://github.com/go-taas/go-taas/compare/v1.57.1...v1.57.2) (2026-10-19)


### Bug Fixes

* **site:** fit diagrams to the page and let readers zoom them ([384a649](https://github.com/go-taas/go-taas/commit/384a64994d07ac2f15e73ae309d285ce3b4e48c3))

## [1.57.1](https://github.com/go-taas/go-taas/compare/v1.57.0...v1.57.1) (2026-10-16)


### Bug Fixes

* **site:** follow the UI language in the documentation browser ([7de14d4](https://github.com/go-taas/go-taas/commit/7de14d444d470c9691b6e92ec5c53d0e089b0813))

# [1.57.0](https://github.com/go-taas/go-taas/compare/v1.56.0...v1.57.0) (2026-10-16)


### Features

* **site:** add bilingual documentation browser and move docs into site ([4130c3a](https://github.com/go-taas/go-taas/commit/4130c3a7ec7e7c0263e35deadbad304daba10d91))

# [1.56.0](https://github.com/go-taas/go-taas/compare/v1.55.0...v1.56.0) (2026-10-16)


### Features

* **deploy:** add helm chart with values-driven dependency configuration ([9930c17](https://github.com/go-taas/go-taas/commit/9930c175ecbedc9f2804c968ee8176351ee977d9))

# [1.55.0](https://github.com/go-taas/go-taas/compare/v1.54.0...v1.55.0) (2026-10-15)


### Features

* **quota:** add per-organization service quota management ([b78b394](https://github.com/go-taas/go-taas/commit/b78b39493104d4bdf9b1bd5c73f199c83c1fdf50))

# [1.54.0](https://github.com/go-taas/go-taas/compare/v1.53.2...v1.54.0) (2026-10-15)


### Features

* **optimization:** add cost optimization recommendations engine and console pages ([ff21027](https://github.com/go-taas/go-taas/commit/ff21027f8b1ffdd82ad90fa40a8925f01a8ae040))

## [1.53.2](https://github.com/go-taas/go-taas/compare/v1.53.1...v1.53.2) (2026-10-14)


### Bug Fixes

* **controller:** complete pod metricsSource fields and harden AIBrix PodAutoscaler writes ([5cd648a](https://github.com/go-taas/go-taas/commit/5cd648a49cd25a9813b80a823b57ce1c0b97ed8f))

## [1.53.1](https://github.com/go-taas/go-taas/compare/v1.53.0...v1.53.1) (2026-10-14)


### Bug Fixes

* **controller:** set CRD-required metricsSources on AIBrix PodAutoscaler ([53dca36](https://github.com/go-taas/go-taas/commit/53dca369a33bab85a592225f017249a548470630))

# [1.53.0](https://github.com/go-taas/go-taas/compare/v1.52.1...v1.53.0) (2026-10-14)


### Features

* **routing:** intelligent model routing groups and decision log ([197b0b4](https://github.com/go-taas/go-taas/commit/197b0b47bf6da353ae7a586b4ed08bd8ebc3f048))

## [1.52.1](https://github.com/go-taas/go-taas/compare/v1.52.0...v1.52.1) (2026-10-13)


### Bug Fixes

* **controller:** set CRD-required scalingStrategy on AIBrix PodAutoscaler ([9a02e15](https://github.com/go-taas/go-taas/commit/9a02e1524efa6ee7da699cd33dc035cb83c13769)), closes [#47](https://github.com/go-taas/go-taas/issues/47)

# [1.52.0](https://github.com/go-taas/go-taas/compare/v1.51.0...v1.52.0) (2026-10-12)


### Features

* **provider:** add external model provider registry and passthrough ([5081721](https://github.com/go-taas/go-taas/commit/5081721227cf847a4a6d556119ce74bf36fc2724)), closes [#48](https://github.com/go-taas/go-taas/issues/48)

# [1.51.0](https://github.com/go-taas/go-taas/compare/v1.50.2...v1.51.0) (2026-10-12)


### Features

* **runtime:** add the distributed inference runtime (AIBrix integration) ([7092cc1](https://github.com/go-taas/go-taas/commit/7092cc1f86bf5150961b70477a611072a70c2404)), closes [#47](https://github.com/go-taas/go-taas/issues/47)

## [1.50.2](https://github.com/go-taas/go-taas/compare/v1.50.1...v1.50.2) (2026-10-10)


### Bug Fixes

* **infer:** keep recently-updated routing policies on top of the list ([345d715](https://github.com/go-taas/go-taas/commit/345d7153f4dda7ede39f412360c3603b241b954c))

## [1.50.1](https://github.com/go-taas/go-taas/compare/v1.50.0...v1.50.1) (2026-10-10)


### Bug Fixes

* **model:** treat non-uuid model ids as a plain catalog miss ([e9d4fbd](https://github.com/go-taas/go-taas/commit/e9d4fbd903357fb8ba0c4ee8dce96d38de07c552))

# [1.50.0](https://github.com/go-taas/go-taas/compare/v1.49.2...v1.50.0) (2026-10-10)


### Features

* **auth:** add api key model scoping proto and error code ([86ecc8c](https://github.com/go-taas/go-taas/commit/86ecc8c991a1fed3010ab81fed74dad8aba0285a))
* **auth:** enforce api key model scope in the data plane ([9b27df5](https://github.com/go-taas/go-taas/commit/9b27df5b72154282fcd0d537e933fca68cf66edd))
* **console:** add model scope ui to the user api keys page ([d8f8947](https://github.com/go-taas/go-taas/commit/d8f8947aab181c36551b5213b1814f734087b499))

## [1.49.2](https://github.com/go-taas/go-taas/compare/v1.49.1...v1.49.2) (2026-10-09)


### Bug Fixes

* **batch:** normalize proto enum status names and poll the detail page in the console ([cadf602](https://github.com/go-taas/go-taas/commit/cadf60245224905374dc1bb8b5b2fa98953b4ade))
* **batch:** promote validating jobs to in_progress in the worker ([8408ad6](https://github.com/go-taas/go-taas/commit/8408ad63b6794175abf1f6544b2ada38c795f8fb))
* **playground:** compare prompt version loosely across string and number ([d058716](https://github.com/go-taas/go-taas/commit/d05871606d37e28047fa1d66164dbc607e8fb64a))
* **prompts:** wrap bare variable names into ${var} in the console dialogs ([0e8777c](https://github.com/go-taas/go-taas/commit/0e8777c8a85adf81d67688a0ad39ab91e67bdf53))

## [1.49.1](https://github.com/go-taas/go-taas/compare/v1.49.0...v1.49.1) (2026-10-09)


### Bug Fixes

* **infer:** require a ready selected target to enable a routing policy ([6ae786d](https://github.com/go-taas/go-taas/commit/6ae786d0d48567ef312b98be5df7acf6f930ead7))

# [1.49.0](https://github.com/go-taas/go-taas/compare/v1.48.0...v1.49.0) (2026-10-08)


### Bug Fixes

* **apikeys:** add create, edit and revoke dialogs with RPM/TPM rate-limit controls ([ad77304](https://github.com/go-taas/go-taas/commit/ad77304a4de814579d29c279d27177dbda257ac3))
* **requestlogs:** add status, API-key, model and time-range filters ([2f83ee8](https://github.com/go-taas/go-taas/commit/2f83ee8ff5c0c8ff6cb2b3bccb97ea61fea7a276))


### Features

* **evaluation:** add prompt evaluation suites with real metered completion runs ([33e4008](https://github.com/go-taas/go-taas/commit/33e40086cabf112e0f68265afaaf78b36f65ac8f)), closes [#44](https://github.com/go-taas/go-taas/issues/44)

# [1.48.0](https://github.com/go-taas/go-taas/compare/v1.47.0...v1.48.0) (2026-10-08)


### Features

* **infer:** add admin inference routing policies with revisioned outbox distribution ([f091a15](https://github.com/go-taas/go-taas/commit/f091a15ae7152e61b809e4b5a56fb6a567f72152)), closes [#45](https://github.com/go-taas/go-taas/issues/45)

# [1.47.0](https://github.com/go-taas/go-taas/compare/v1.46.1...v1.47.0) (2026-10-08)


### Features

* **batch,prompt:** add batch inference and prompt management ([7218ca4](https://github.com/go-taas/go-taas/commit/7218ca4ccf69bdfeeb7e795e1df15d863537b48d))

## [1.46.1](https://github.com/go-taas/go-taas/compare/v1.46.0...v1.46.1) (2026-10-02)


### Bug Fixes

* **cluster:** add cluster_id to inference services (MC-1) ([4127797](https://github.com/go-taas/go-taas/commit/412779717445432c1720419c2451668ac61bd47b)), closes [#40](https://github.com/go-taas/go-taas/issues/40)
* **docs:** gate the docs RPC by the member role (AD-1) ([ac12515](https://github.com/go-taas/go-taas/commit/ac1251589759ab30cd9813c3a6275d3fcf04bd55))
* **export:** use user API client and gate export RPC by member role (DE-1, DE-2) ([cd26df1](https://github.com/go-taas/go-taas/commit/cd26df10ee29356ae8414553f0627c4e8311d86e)), closes [#41](https://github.com/go-taas/go-taas/issues/41)

# [1.46.0](https://github.com/go-taas/go-taas/compare/v1.45.0...v1.46.0) (2026-10-02)


### Features

* **export:** add data export and privacy (feature [#41](https://github.com/go-taas/go-taas/issues/41)) ([5f023d2](https://github.com/go-taas/go-taas/commit/5f023d22625cb7aecae42edc98379d0c62366a00))

# [1.45.0](https://github.com/go-taas/go-taas/compare/v1.44.0...v1.45.0) (2026-10-02)


### Features

* **cluster:** add multi-cluster management (feature [#40](https://github.com/go-taas/go-taas/issues/40)) ([fb4fddc](https://github.com/go-taas/go-taas/commit/fb4fddc424285706505230bb274c2603d96511b6))
* **finetune:** add model fine-tuning management (feature [#39](https://github.com/go-taas/go-taas/issues/39)) ([cd6b938](https://github.com/go-taas/go-taas/commit/cd6b938ed0763b27caa26a20e7d11e06ea533a3b))

# [1.44.0](https://github.com/go-taas/go-taas/compare/v1.43.0...v1.44.0) (2026-10-02)


### Features

* **docs:** add API documentation explorer (feature [#38](https://github.com/go-taas/go-taas/issues/38)) ([5c79741](https://github.com/go-taas/go-taas/commit/5c79741ddd0fad28dadafcdad9c232b58b508a14))

# [1.43.0](https://github.com/go-taas/go-taas/compare/v1.42.0...v1.43.0) (2026-10-02)


### Features

* **metrics:** add per-service resource metrics (feature [#37](https://github.com/go-taas/go-taas/issues/37)) ([828caba](https://github.com/go-taas/go-taas/commit/828caba0616e9778a8b0a3e60128999bd12107cb))

# [1.42.0](https://github.com/go-taas/go-taas/compare/v1.41.2...v1.42.0) (2026-10-02)


### Bug Fixes

* **nano:** address 4 in-scope Copilot findings on PR [#14](https://github.com/go-taas/go-taas/issues/14) ([86fa40b](https://github.com/go-taas/go-taas/commit/86fa40b5817e6ae2b888b16cb7ef7d4fa03c17db))
* **nano:** sum settlement terms exactly and round to whole raw once ([56e8661](https://github.com/go-taas/go-taas/commit/56e86617e883d3a558b48e8c971adb99972a10c7))


### Features

* **nano:** exact per-inference settlement amount, kept at 30-decimal raw ([37da8d9](https://github.com/go-taas/go-taas/commit/37da8d9d138eca435cc7edfdd617d9fc3869304c)), closes [#7](https://github.com/go-taas/go-taas/issues/7)

## [1.41.2](https://github.com/go-taas/go-taas/compare/v1.41.1...v1.41.2) (2026-10-01)


### Bug Fixes

* **infer:** gate ListServiceLogPods by caller role ([a0bbf7e](https://github.com/go-taas/go-taas/commit/a0bbf7e510c168b2ded0c9af8d2240e002d812cb)), closes [#33](https://github.com/go-taas/go-taas/issues/33)
* **model:** migrate stale global active-version index ([d4bd9e4](https://github.com/go-taas/go-taas/commit/d4bd9e4bc32822038636a3153d5e428b07380b62))

## [1.41.1](https://github.com/go-taas/go-taas/compare/v1.41.0...v1.41.1) (2026-10-01)


### Bug Fixes

* **infer:** gate admin log/deployment and compare RPCs by role ([5b771c4](https://github.com/go-taas/go-taas/commit/5b771c4bde705db9c6b23f8dfac42ee71e061c3b)), closes [#33](https://github.com/go-taas/go-taas/issues/33) [#34](https://github.com/go-taas/go-taas/issues/34) [#35](https://github.com/go-taas/go-taas/issues/35)
* **model:** gate admin model-version RPCs by caller role ([9206d7e](https://github.com/go-taas/go-taas/commit/9206d7e64e2ab0e83df9f1d46eaab7b32660fb99)), closes [#32](https://github.com/go-taas/go-taas/issues/32)
* **model:** make active-version unique index per-model ([0d4ea31](https://github.com/go-taas/go-taas/commit/0d4ea31a94fb442a1a378edd45858b326526521a)), closes [#32](https://github.com/go-taas/go-taas/issues/32)
* **service:** surface error state when service logs pod enumeration fails ([3626c72](https://github.com/go-taas/go-taas/commit/3626c72161d54ecc572f90761bba90b9666b4c29)), closes [#33](https://github.com/go-taas/go-taas/issues/33)

# [1.41.0](https://github.com/go-taas/go-taas/compare/v1.40.0...v1.41.0) (2026-10-01)


### Bug Fixes

* **fvt:** remove duplicate package declaration in playground compare test ([0026c9e](https://github.com/go-taas/go-taas/commit/0026c9e014f887334e62b209d2afef2c57eb8cf5))


### Features

* **forecast:** usage & cost forecasting with confidence bands ([22495e2](https://github.com/go-taas/go-taas/commit/22495e277a043ef6e518cc0843456e504cb5c389))

# [1.40.0](https://github.com/go-taas/go-taas/compare/v1.39.0...v1.40.0) (2026-10-01)


### Bug Fixes

* **fvt:** remove duplicate package declarations in fvt tests ([585e325](https://github.com/go-taas/go-taas/commit/585e325bd6eb7f488b9cc5c5af65829378b5812f))


### Features

* **playground:** model playground comparison (feature-35) ([888c7fa](https://github.com/go-taas/go-taas/commit/888c7facc31a198ce9603d324e70d1787c08fda1))

# [1.39.0](https://github.com/go-taas/go-taas/compare/v1.38.0...v1.39.0) (2026-10-01)


### Features

* **deploy:** deployment history & audit with rollback (feature-34) ([303ebd8](https://github.com/go-taas/go-taas/commit/303ebd8c2f361d26530f1ccd76596b5652a07301))

# [1.38.0](https://github.com/go-taas/go-taas/compare/v1.37.1...v1.38.0) (2026-10-01)


### Features

* **model:** model versioning & rollback (feature-32) ([1818c19](https://github.com/go-taas/go-taas/commit/1818c19854b873cde2fa21164fb8b790ca668a7e))
* **service:** inference service logs viewer (feature-33) ([fbdeba5](https://github.com/go-taas/go-taas/commit/fbdeba5dd3078a4eb819bc359cfb80aafa6f9c7a))

## [1.37.1](https://github.com/go-taas/go-taas/compare/v1.37.0...v1.37.1) (2026-10-01)


### Bug Fixes

* **cost:** bind GetCostAnalyticsOverview on the user prefix ([6cea6b3](https://github.com/go-taas/go-taas/commit/6cea6b3d5212286265209735a5baf62627e6ffe3))
* **errors:** bind GetErrorAnalysisOverview on the user prefix ([8cdf8ae](https://github.com/go-taas/go-taas/commit/8cdf8aee5e966cf694cb274bc864284e1a732aa7))
* **usage:** bind GetUsageKeysOverview on the user prefix ([e48e2c3](https://github.com/go-taas/go-taas/commit/e48e2c348d413efac123c5aa7134283e96135cfa))

# [1.37.0](https://github.com/go-taas/go-taas/compare/v1.36.0...v1.37.0) (2026-10-01)


### Features

* **errors:** error analysis (feature-31) ([5fffd81](https://github.com/go-taas/go-taas/commit/5fffd81e24a1145ecfd807ee0a45e364501271f0))

# [1.36.0](https://github.com/go-taas/go-taas/compare/v1.35.0...v1.36.0) (2026-10-01)


### Features

* **cost:** cost analytics dashboard (feature-29) ([cef0698](https://github.com/go-taas/go-taas/commit/cef06982e19fb1c20268ea4d5f52b45cd53ed871))
* **status:** system health and service status (feature-30) ([7bb5357](https://github.com/go-taas/go-taas/commit/7bb53571fbd3dabf2d50212abb18d93da8dd490c))

# [1.35.0](https://github.com/go-taas/go-taas/compare/v1.34.0...v1.35.0) (2026-10-01)


### Features

* **usage:** API key usage analytics (feature-28) ([8dc3273](https://github.com/go-taas/go-taas/commit/8dc32738f515ca6976eaae3602955e2f02f05f57))

# [1.34.0](https://github.com/go-taas/go-taas/compare/v1.33.1...v1.34.0) (2026-10-01)


### Features

* **tracing:** request tracing with latency breakdown ([a5c2909](https://github.com/go-taas/go-taas/commit/a5c290992ff6628a40fbfa2876bb76f51fb2aabe))

## [1.33.1](https://github.com/go-taas/go-taas/compare/v1.33.0...v1.33.1) (2026-10-01)


### Bug Fixes

* **notification:** refresh bell badge immediately after mark-all-read ([9cb896b](https://github.com/go-taas/go-taas/commit/9cb896bb31a01258c109c71f497b32ef74644945))

# [1.33.0](https://github.com/go-taas/go-taas/compare/v1.32.2...v1.33.0) (2026-10-01)


### Features

* **notification:** add notification center & threshold alerts (feature 26) ([255a546](https://github.com/go-taas/go-taas/commit/255a546aa32804b5fcb2c6108c81a978030c9ca7))

## [1.32.2](https://github.com/go-taas/go-taas/compare/v1.32.1...v1.32.2) (2026-10-01)


### Bug Fixes

* **billing:** gate admin billing-reports RPCs by org role ([ad4d26d](https://github.com/go-taas/go-taas/commit/ad4d26de2d8f4ecde327db045fb9ac2a1ab7b5aa))

## [1.32.1](https://github.com/go-taas/go-taas/compare/v1.32.0...v1.32.1) (2026-09-30)


### Bug Fixes

* **billing:** use realm-scoped api client on user billing reports page ([7c66c49](https://github.com/go-taas/go-taas/commit/7c66c493c36c8c8c99d3c8ae6168fbecc49d18ce))

# [1.32.0](https://github.com/go-taas/go-taas/compare/v1.31.1...v1.32.0) (2026-09-30)


### Features

* **billing:** billing reports and CSV export (feature 25) ([c62a916](https://github.com/go-taas/go-taas/commit/c62a916cea73c4be3b25446976133b3ceb42a5fe))

## [1.31.1](https://github.com/go-taas/go-taas/compare/v1.31.0...v1.31.1) (2026-09-30)


### Bug Fixes

* **observability:** extract model id from second-to-last path segment ([8bc05ca](https://github.com/go-taas/go-taas/commit/8bc05cac8a5078fedcf419f31f90effc705016cb))

# [1.31.0](https://github.com/go-taas/go-taas/compare/v1.30.0...v1.31.0) (2026-09-30)


### Features

* **observability:** model observability dashboard (feature 24) ([b32643f](https://github.com/go-taas/go-taas/commit/b32643f6237c5ab24861665c19f68dcb609a5670))

# [1.30.0](https://github.com/go-taas/go-taas/compare/v1.29.0...v1.30.0) (2026-09-29)


### Features

* **webhook:** webhook notifications and event subscriptions (feature 23) ([f612da2](https://github.com/go-taas/go-taas/commit/f612da25f5918c0fb27ce32faacb15bfc8ebd8f5))

# [1.29.0](https://github.com/go-taas/go-taas/compare/v1.28.0...v1.29.0) (2026-09-28)


### Features

* **compose:** create and clean up cluster resources on up/down ([f38b4d1](https://github.com/go-taas/go-taas/commit/f38b4d1a11402be7084984a887a450e1df4c5954))

# [1.28.0](https://github.com/go-taas/go-taas/compare/v1.27.0...v1.28.0) (2026-09-28)


### Bug Fixes

* **compose:** share the JuiceFS FUSE mount with the control plane ([9d131f8](https://github.com/go-taas/go-taas/commit/9d131f81f0bbff990f27ad770e9f99c5c7043a2e))
* **controller:** request accelerator resources and serve model from weights FS ([bea8e71](https://github.com/go-taas/go-taas/commit/bea8e7103edd58b73b5c7a388685695f51634358))
* **image:** apply the vendor-match rule across all engine accelerators ([b1c8aa0](https://github.com/go-taas/go-taas/commit/b1c8aa0a1153b96d0f9ba6826d2641ebd7c995c9))


### Features

* **compose:** mount JuiceFS weights and wire Harbor config from .env ([209de32](https://github.com/go-taas/go-taas/commit/209de32160c1ed61007fe2d13a398b6df062f3bd))
* **config:** add harbor, model weightsDir and controller weights config ([87e9525](https://github.com/go-taas/go-taas/commit/87e9525deee8ae3c4914df11dce4d7b6ab7505f5))
* **console:** redesign UI and add English/Chinese i18n ([3a48d82](https://github.com/go-taas/go-taas/commit/3a48d82d237ca6bce49999b6104fb1c32758fba4))
* **controller:** provision JuiceFS-backed weights PVC for inference pods ([8fad31d](https://github.com/go-taas/go-taas/commit/8fad31d354b33b09e89cfd36741e2b9934b64660))
* **image:** import engine images into internal Harbor project ([e6c752b](https://github.com/go-taas/go-taas/commit/e6c752bad8cceee50b7139003639f93d1bb680e0))
* **model:** download weights from ModelScope and HuggingFace hubs ([3771400](https://github.com/go-taas/go-taas/commit/37714004d676f947465366ce97b9697bed767697))

# [1.27.0](https://github.com/go-taas/go-taas/compare/v1.26.2...v1.27.0) (2026-09-27)


### Features

* **controller:** manage a real cluster via kubeconfig in compose ([283f5b4](https://github.com/go-taas/go-taas/commit/283f5b4ef5589aa9f1c0eb5af80d5606a151df98))

## [1.26.2](https://github.com/go-taas/go-taas/compare/v1.26.1...v1.26.2) (2026-09-27)


### Bug Fixes

* **auth:** omit empty attribute_mapping on provider create ([6c8a3d7](https://github.com/go-taas/go-taas/commit/6c8a3d7a7d7500d310b54fe42dc47e35b711ccf4))

## [1.26.1](https://github.com/go-taas/go-taas/compare/v1.26.0...v1.26.1) (2026-09-27)


### Bug Fixes

* **auth:** seed admin org membership and harden compose login e2e ([f163acd](https://github.com/go-taas/go-taas/commit/f163acd4390ccc14158b6eba11f1f9e4f15e16cb))

# [1.26.0](https://github.com/go-taas/go-taas/compare/v1.25.0...v1.26.0) (2026-09-27)


### Bug Fixes

* **auth:** resolve lint issues and harden compose-seed coverage ([642ddd6](https://github.com/go-taas/go-taas/commit/642ddd689aa58d91125d49fddebd438ecc40f6b7))


### Features

* **auth:** implement SSOPasswordLogin and SwitchSurface ([2d01206](https://github.com/go-taas/go-taas/commit/2d0120604041f68b7c077cf14763a6e57d180344))
* **auth:** seed the compose Keycloak provider and admin user ([1bcd67a](https://github.com/go-taas/go-taas/commit/1bcd67ac4f21d0667174e66472bd32b28e64dd7e))
* **compose:** seed Keycloak admin user and Direct Access Grants ([50c28f4](https://github.com/go-taas/go-taas/commit/50c28f47f59274d555dd81f14a12443edfb13f0d))
* **web:** add custom login pages and surface switch buttons ([a48d800](https://github.com/go-taas/go-taas/commit/a48d8007fe72faa64cc5a422c650d8a4c050d04d))

# [1.25.0](https://github.com/go-taas/go-taas/compare/v1.24.0...v1.25.0) (2026-09-27)


### Features

* **auth:** add PasswordGrant to the IdP plugin framework ([32c0489](https://github.com/go-taas/go-taas/commit/32c04894a5f0e036dfe04a491febbb9731a2453f))
* **auth:** add SSOPasswordLogin and SwitchSurface RPCs ([cc43e8a](https://github.com/go-taas/go-taas/commit/cc43e8a3168bd5b6f61faf4c98f6fa2cd6a9f763))
* **config:** add auth.adminRoles admin-role set ([3500cd5](https://github.com/go-taas/go-taas/commit/3500cd5c0fbc7325875bf092df4ce9e070375158))

# [1.24.0](https://github.com/go-taas/go-taas/compare/v1.23.0...v1.24.0) (2026-09-27)


### Bug Fixes

* **services:** resolve org from session when present ([730b4ed](https://github.com/go-taas/go-taas/commit/730b4ed514e8c328435101df229315c4423c718c)), closes [#7](https://github.com/go-taas/go-taas/issues/7)


### Features

* **console:** redirect unauthenticated pages to login ([eebd05d](https://github.com/go-taas/go-taas/commit/eebd05d801575af4e647d0d797870cc8416ae108))

# [1.23.0](https://github.com/go-taas/go-taas/compare/v1.22.0...v1.23.0) (2026-09-27)


### Features

* **ui:** use logo in the console ([0c419b6](https://github.com/go-taas/go-taas/commit/0c419b6d16bfd0da3c95836ebef6f2ba8b3dc8b3))

# [1.22.0](https://github.com/go-taas/go-taas/compare/v1.21.0...v1.22.0) (2026-09-26)


### Features

* **infer:** add SDK quickstart inference endpoint and page ([a6e4a99](https://github.com/go-taas/go-taas/commit/a6e4a99b3b65eb8f91c15662a6ec291232432d32)), closes [#21](https://github.com/go-taas/go-taas/issues/21)

# [1.21.0](https://github.com/go-taas/go-taas/compare/v1.20.0...v1.21.0) (2026-09-26)


### Features

* **controller:** make reconcile namespace configurable ([53f3fe3](https://github.com/go-taas/go-taas/commit/53f3fe346c7ba36a809c447ca4b033b089ee1696))

# [1.20.0](https://github.com/go-taas/go-taas/compare/v1.19.0...v1.20.0) (2026-09-26)


### Bug Fixes

* **infer:** create load_tests in Migrate and index it by model+state ([f421ae8](https://github.com/go-taas/go-taas/commit/f421ae89383a5729b4588d9e4e67468ac01186ea))
* **infer:** guard malformed identifiers in load-test lookups ([2b6875a](https://github.com/go-taas/go-taas/commit/2b6875a3b52a1f67672653a60b6b89bf2ff7d245))
* **infer:** return 10311 for an unknown load-test target ([94fd8a3](https://github.com/go-taas/go-taas/commit/94fd8a3388cd1394d046793b93d4c2b74f674696))


### Features

* **infer:** add inference load testing with async runner ([82ee1f7](https://github.com/go-taas/go-taas/commit/82ee1f7eb23a2c57ffe7c5dd9d25f73c8b0c75b0))
* **web:** add load testing pages on both console surfaces ([74f4e3d](https://github.com/go-taas/go-taas/commit/74f4e3d8433d2fb7d5a047b8f2005660605cb0a0))

# [1.19.0](https://github.com/go-taas/go-taas/compare/v1.18.1...v1.19.0) (2026-09-26)


### Features

* **web:** redesign console with AI-native SaaS design system ([0c63483](https://github.com/go-taas/go-taas/commit/0c6348371893ce9923b98a67cb7f1e7d1ea2742d)), closes [#7c3](https://github.com/go-taas/go-taas/issues/7c3) [#0891b2](https://github.com/go-taas/go-taas/issues/0891b2)

## [1.18.1](https://github.com/go-taas/go-taas/compare/v1.18.0...v1.18.1) (2026-09-26)


### Bug Fixes

* **image:** render departed card types in compatibility grid ([5353146](https://github.com/go-taas/go-taas/commit/53531466084d1b126d66e2c0afc136b27ff47917))

# [1.18.0](https://github.com/go-taas/go-taas/compare/v1.17.0...v1.18.0) (2026-09-26)


### Features

* **image:** add model x engine x card-type compatibility matrix ([fef65a0](https://github.com/go-taas/go-taas/commit/fef65a0260ee014a8b9c1e469ec613c1f4e8b5a5))

# [1.17.0](https://github.com/go-taas/go-taas/compare/v1.16.1...v1.17.0) (2026-09-26)


### Features

* **auth:** resolve OIDC endpoints via discovery for Keycloak ([4d1ee5d](https://github.com/go-taas/go-taas/commit/4d1ee5d09d95bc800ada166254d233a5fd0365f5))

## [1.16.1](https://github.com/go-taas/go-taas/compare/v1.16.0...v1.16.1) (2026-09-26)


### Bug Fixes

* **accelerator:** share projection cache between consumer and service ([bc1e5df](https://github.com/go-taas/go-taas/commit/bc1e5df2757e0d362bfee9bfe21c15373d67b471))

# [1.16.0](https://github.com/go-taas/go-taas/compare/v1.15.0...v1.16.0) (2026-09-26)


### Features

* **accelerator:** add inventory proto, projection cache and admin RPCs ([3331911](https://github.com/go-taas/go-taas/commit/3331911d39b95eb28a08f7926ab4ff4f1b02cc82)), closes [#18](https://github.com/go-taas/go-taas/issues/18)
* **config:** add accelerator inventory config section ([afba0d0](https://github.com/go-taas/go-taas/commit/afba0d04435aecbfe3f70b6076521715d98b9ea3))
* **controller:** collect and publish accelerator inventory snapshot ([557f161](https://github.com/go-taas/go-taas/commit/557f1617fda0c96a1497fbcd5368ed13721c9913))
* **image:** add warmup-task-for-node narrow read provider ([787adbc](https://github.com/go-taas/go-taas/commit/787adbcfddda6daa582269c1c1ba4627af94263d))
* **web:** add accelerator inventory pages on the admin console ([5be3371](https://github.com/go-taas/go-taas/commit/5be3371a5459ca5a4a753b1e9b11f7089b2d0307))

# [1.15.0](https://github.com/go-taas/go-taas/compare/v1.14.0...v1.15.0) (2026-09-25)


### Features

* **controller:** reconcile HPA lifecycle and scale-to-zero ([3ce9f75](https://github.com/go-taas/go-taas/commit/3ce9f75d1e3ca82bcd7993f94f73406e0f103704)), closes [#16](https://github.com/go-taas/go-taas/issues/16)
* **infer:** add autoscaling policy proto, error code and config ([b3e4cf7](https://github.com/go-taas/go-taas/commit/b3e4cf7c16806fc1baa6c19a90e1c1f79d7a7dfc))
* **infer:** implement autoscaling policy RPCs and concurrency consumer ([449ca5a](https://github.com/go-taas/go-taas/commit/449ca5af0715a4ab53996ab0f7fd01218ecf190e))
* **model:** add user-realm autoscaling projection and GetAvailableModel ([fbd10fe](https://github.com/go-taas/go-taas/commit/fbd10feaa9e9ad9f2e1f5e321722f1421777478a)), closes [#16](https://github.com/go-taas/go-taas/issues/16)
* **web:** add autoscaling pages on both console surfaces ([6a15c4b](https://github.com/go-taas/go-taas/commit/6a15c4bd2a499be1f6c48d9b0c0f290c234aa9f1))

# [1.14.0](https://github.com/go-taas/go-taas/compare/v1.13.0...v1.14.0) (2026-09-25)


### Features

* **audit:** add audit logging and activity export ([cafac59](https://github.com/go-taas/go-taas/commit/cafac59f1e6666ce40ec772fbacb8a50b4795663))

# [1.13.0](https://github.com/go-taas/go-taas/compare/v1.12.1...v1.13.0) (2026-09-25)


### Features

* **billing:** add payments, invoices and auto-recharge ([bbf49a2](https://github.com/go-taas/go-taas/commit/bbf49a2d8fb64c39042139dadd49247a6276e281))

## [1.12.1](https://github.com/go-taas/go-taas/compare/v1.12.0...v1.12.1) (2026-09-25)


### Bug Fixes

* **console:** make the surface router reactive to route changes ([9e4d230](https://github.com/go-taas/go-taas/commit/9e4d230699220f1579fe7d187210c9fbb3ee172d))

# [1.12.0](https://github.com/go-taas/go-taas/compare/v1.11.0...v1.12.0) (2026-09-25)


### Features

* **console:** split the end-user console from the admin console ([4f8118f](https://github.com/go-taas/go-taas/commit/4f8118f3ce2179e6bdb12d212e5a0f261f5b14d5))

# [1.11.0](https://github.com/go-taas/go-taas/compare/v1.10.0...v1.11.0) (2026-09-25)


### Features

* **model:** add per-tenant model authorization ([ff35760](https://github.com/go-taas/go-taas/commit/ff3576022f8049ad0e23cf53677c62c60ab1382e))

# [1.10.0](https://github.com/go-taas/go-taas/compare/v1.9.0...v1.10.0) (2026-09-25)


### Bug Fixes

* **nano:** correct Raw() copy, zero-value safety, parser malformed-input rejection, and doc wording ([e7445bd](https://github.com/go-taas/go-taas/commit/e7445bda4f59d36df3f7ba6ad5f1606d02e0cbd7))
* **nano:** replace if/else chain with tagged switch to satisfy golangci-lint QF1003 ([b7c01a7](https://github.com/go-taas/go-taas/commit/b7c01a79c9159ea557f6333ad5a43f5aeff27bcf))
* **nano:** return Raw() copy, reject malformed inputs like '.' or '+', fix doc phrasing ([be169e9](https://github.com/go-taas/go-taas/commit/be169e9614f25b009d931d7197715858f8aaa87e))
* **nano:** sign-normalize Format for negative amounts so Sub results render as valid decimals ([34a1469](https://github.com/go-taas/go-taas/commit/34a14697098a7c27c78e58b2c66de031fa0bf7c6))


### Features

* **nano:** exact 30-decimal XNO amount primitives for sub-cent settlement ([5cf5f11](https://github.com/go-taas/go-taas/commit/5cf5f119ad89b1c4ef6164431c6af1e9ef8c7991))

# [1.9.0](https://github.com/go-taas/go-taas/compare/v1.8.0...v1.9.0) (2026-09-24)


### Features

* **console:** add request logs and playground pages (feature-12) ([fa73c46](https://github.com/go-taas/go-taas/commit/fa73c4678645c9d8ed7dae89010d62d67bc9764d))
* **metering,infer:** add request logs and playground proxy (feature-12) ([d08b2f8](https://github.com/go-taas/go-taas/commit/d08b2f89b003af877ff393caf450925c8760c632))

# [1.8.0](https://github.com/go-taas/go-taas/compare/v1.7.0...v1.8.0) (2026-09-24)


### Features

* **auth,billing:** add per-key rate limits and org spend limits (feature-11) ([4c83708](https://github.com/go-taas/go-taas/commit/4c83708de4639bd480de779dc79b6e10aa3b8291))
* **console:** add rate limit and spend limit fields (feature-11) ([2846bea](https://github.com/go-taas/go-taas/commit/2846beaac6532e5946c73c31ece018037de1cb46))

# [1.7.0](https://github.com/go-taas/go-taas/compare/v1.6.0...v1.7.0) (2026-09-24)


### Features

* **console:** add members and invitations pages (feature-10) ([94a5265](https://github.com/go-taas/go-taas/commit/94a52653498328e07be8d8c0764cf4571d2ef3d4))
* **tenancy:** add org members roles and invitations RBAC (feature-10) ([3768626](https://github.com/go-taas/go-taas/commit/3768626c5a553e8c937f50243d654c371f78c62e))

# [1.6.0](https://github.com/go-taas/go-taas/compare/v1.5.0...v1.6.0) (2026-09-24)


### Features

* **console:** add usage dashboard with chart, metric toggle, CSV export and balance widget (feature-09) ([4cb4a42](https://github.com/go-taas/go-taas/commit/4cb4a42d0061cfa2d8cbbc8c42b082e29af7ed0b))
* **metering:** add usage dashboard and per-request cost attribution (feature-09) ([9c93881](https://github.com/go-taas/go-taas/commit/9c93881c26bb0b68cb78f4c2e6c1d4814220d301))

# [1.5.0](https://github.com/go-taas/go-taas/compare/v1.4.0...v1.5.0) (2026-09-24)


### Features

* **billing:** implement balance and quota account modes with ledger (feature-08) ([f4e0e95](https://github.com/go-taas/go-taas/commit/f4e0e956c3f8a33e7fd9f26262ecab834d78fa3a))
* **console:** add billing accounts page with recharge and quota dialogs (feature-08) ([e50716f](https://github.com/go-taas/go-taas/commit/e50716f7a206d9d7d082b38f8dd0b3b516ea08d5))

# [1.4.0](https://github.com/go-taas/go-taas/compare/v1.3.0...v1.4.0) (2026-09-24)


### Features

* **auth:** implement SSO federation with OIDC, SAML and LDAP providers (feature-07) ([7222f16](https://github.com/go-taas/go-taas/commit/7222f161a96a23e97cfd3ecf2cdf33579459da1e))
* **console:** add organizations and projects pages with org switcher (feature-06) ([a286f85](https://github.com/go-taas/go-taas/commit/a286f85233ff1bea8b054bbf77675ff16299155c))
* **console:** add SSO login, providers and identity bindings pages (feature-07) ([4a5f0a2](https://github.com/go-taas/go-taas/commit/4a5f0a22fe98df3e5bbd4053d0f772f3f8a78348))
* **tenancy:** implement organization and project multi-tenancy (feature-06) ([0d3df75](https://github.com/go-taas/go-taas/commit/0d3df7591a868dc3feec9fd0f8730ad39597d8a6))

# [1.3.0](https://github.com/go-taas/go-taas/compare/v1.2.0...v1.3.0) (2026-09-24)


### Features

* **site:** add bilingual static intro site for GitHub Pages ([cea7734](https://github.com/go-taas/go-taas/commit/cea773457b603b9123a7fe60fe12e8f1b38c8fb8))

# [1.2.0](https://github.com/go-taas/go-taas/compare/v1.1.0...v1.2.0) (2026-09-24)


### Bug Fixes

* **metering:** map malformed voucher ids to 10403 instead of internal error ([95400dc](https://github.com/go-taas/go-taas/commit/95400dcffe8b6b8b6220be4815d3474bf77d9155))
* **web:** repair console routing and api-key list, polish compose workflow ([e6d803c](https://github.com/go-taas/go-taas/commit/e6d803c2c855707c24ab38f839bfc68d075e4ff4))


### Features

* **api,web:** split admin surface under /api/v1/admin and /admin console prefix ([da83572](https://github.com/go-taas/go-taas/commit/da83572ff244c13a2b547fd12d5e66739af105b8))
* **billing:** implement price matrix, tiered pricing and charging engine (feature-05) ([c17da8a](https://github.com/go-taas/go-taas/commit/c17da8a3a130d5c28ad781506a4a59c946b30960))
* **image:** add db-backed image registry and warmup pre-pull ([d7eaa31](https://github.com/go-taas/go-taas/commit/d7eaa315e2215406682320c81c836cc0dec041c9))
* **metering:** add token vouchers, hourly settlement and usage queries ([ca469a7](https://github.com/go-taas/go-taas/commit/ca469a71555278694ee215a11a37d932f428ebbf))

# [1.1.0](https://github.com/go-taas/go-taas/compare/v1.0.0...v1.1.0) (2026-09-23)


### Features

* **auth:** add API key lifecycle management ([b4f8f9d](https://github.com/go-taas/go-taas/commit/b4f8f9de77c5f1216d92c05887c4e6d903bac11e))
* **model,infer:** add model catalog and one-click deployment ([9da37a0](https://github.com/go-taas/go-taas/commit/9da37a08b57a5cbc1c9d3464c6fc58cb718f3579))
* **web:** add admin console for api keys, model catalog and inference services ([57969d4](https://github.com/go-taas/go-taas/commit/57969d4b33b1791ee7fdc06833b4d0e4c2ea3a95))

# 1.0.0 (2026-09-16)


### Bug Fixes

* address PR review build workflow issues ([802970f](https://github.com/go-taas/go-taas/commit/802970fff9e9efda56ef6d1e41479e43d1ff5292))


### Features

* scaffold Go codebase foundation ([701cab5](https://github.com/go-taas/go-taas/commit/701cab58226f7a7c3f3f95bc932d532bfeecf667))

# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Versions and entries below this notice are generated automatically by
semantic-release from Conventional Commits; do not edit them by hand.
