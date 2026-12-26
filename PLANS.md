KubeVerdict — Proje planı
Repo: kube-verdict-2
Çalışma adı: KubeVerdict (Kanıtlı Yama, önceki çalışma adı PatchProof)
Durum: 25 Aralık 2026 — M0, M1, M2 ve M3 tamamlandı. readOnlyRootFilesystem yamaları iki yolla denenebiliyor: terminalden kube-verdict-2 run ile, veya make install ile kurulan operatöre ValidationRun kaydı vererek. Her ikisi de yalnızca yerel Kind cluster'larında çalışır. Hedef Kyverno politikası terminalde --policy, operatörde spec.targetPolicy ile seçiliyor; require-ro-rootfs ve require-run-as-nonroot destekleniyor. Hedef verilmezse eski davranış sürüyor.
Çalışma biçimi: Bir milestone planla → Mert onaylasın → uygula ve test et → sonuçları yaz → dur.
Don't trust the patch. Trust the evidence.

1. Projenin amacı
DevOps ekiplerinin güvenlik düzeltmelerini canlı ortamı bozma korkusu olmadan değerlendirmesine yardım etmek. Örneğin bir Deployment'ın readOnlyRootFilesystem ayarını etkinleştirmek istenebilir. Ancak uygulama /tmp alanına yazıyorsa yama statik kontrolden geçse bile uygulama çalışmayabilir.

KubeVerdict önce sağlıklı bir baseline oluşturur, aday yamayı izole test ortamında uygular, güvenlik kontrolü ve çalışma zamanı testleriyle değerlendirir. Kötü yamayı nedenleriyle reddeder; düzeltilmiş yamayı yeniden deneyebilir. Gelecekte aynı akışta işlevsellik, dayanıklılık ve kaynak/maliyet etkisi için kanıt üretip insan onayına sunar.

Bu bir güvenlik tarayıcısı, Kubernetes dağıtımı veya otonom production deployment aracı değildir. Test sonuçları mutlak güvenlik kanıtı değildir; ölçülen koşullarla sınırlıdır.
2. Hedef mimari (taslak)
Manuel bulgu + aday manifest (MVP)
             │
             ▼
KubeVerdict Controller / ValidationRun (taslak API)
             │
             ▼
Validation worker → izole Kind test ortamı
             │
             ├─ baseline: güvenlik bulgusu + sağlıklı işlev
             ├─ aday yama: aynı kontrollü senaryo
             ├─ hedef politika + runtime smoke testi
             └─ loglar / olaylar / ölçümler
             │
             ▼
Verdict + evidence → yalnızca test kaynaklarını temizle
Nihai tasarımda bulgular Kyverno/Trivy/Kubescape'ten gelebilir, aday yama manuel veya AI tarafından üretilebilir. AI başarısızlık kanıtından revizyon önerebilir; doğrulama kararını test motoru verir. Sonraki aşamada dayanıklılık ve kaynak tüketimi ölçülür, başarılı sonuçtan insan onaylı GitOps PR hazırlanır.

Önerilen, henüz kesinleşmemiş roller:
- Go + Kubebuilder/controller-runtime: controller, CRD, durum yönetimi.
- Kind: yerel ve geçici deney cluster'ı; ilk entegrasyon aşamasında cluster yaşam döngüsünü yerel runner yönetebilir. Controller'ın Docker socket'ine erişmesi gerekmez.
- Doğrudan belirlenmiş smoke test ve hedef manifest kontrolü: ilk sürümün doğrulama motoru.
- Kyverno, k6, OpenTelemetry, Chaos Mesh, OpenCost, GitHub API, Helm ve LLM: ihtiyaç oluştuğu milestone'da değerlendirilir.
- Başlangıçta tek repo ve küçük Go bileşenleri. Dashboard, merkezi DB ve mesaj kuyruğu şimdilik yok.
3. İlk deney: başarı tanımı
Demo uygulaması sadece sentetik veriyle çalışır, başlatılırken /tmp altında dosya oluşturmayı zorunlu tutar ve bir HTTP smoke endpoint'i sunar.
Koşul	Beklenen güvenlik değerlendirmesi	Beklenen işlevsellik	Beklenen verdict
Baseline: root FS yazılabilir	Hedef ihlal mevcut	Smoke başarılı	Sağlıklı başlangıç, yama onayı değil
A: salt okunur root FS	Hedef ihlal giderilmiş	Uygulama başlamaz / smoke başarısız; hata kanıtı	FAIL
B: salt okunur root FS + sınırlı emptyDir ile /tmp	Hedef ihlal giderilmiş	Smoke başarılı	PASS (yalnızca MVP kontrolleri)
Baseline sağlıksız / ortam hatası / kanıt eksik	Belirli olmayabilir	Belirli olmayabilir	INCONCLUSIVE
Bu tablo hipotezdir, ölçüm sonucu değildir. A ve B aynı image, giriş verisi ve test prosedürü ile ayrı temiz deneylerde değerlendirilir; candidate'ın gerçekten uygulandığı doğrulanır. emptyDir istisnasının izin verilen güvenlik politikalarına uygunluğu ayrıca kontrol edilir. Gerçek cluster üzerinde test edilince beklenen ve gözlenen sonuçlar belgelenir.

Kanıt taslağı:
- Run ID, zaman, test ortamı kimliği, image ve manifest/patch özeti veya hash'i.
- Baseline ve adayın hedef politika, readiness ve HTTP smoke kontrol sonuçları.
- Hata kayıtları güvenli biçimde, hassas değerler çıkarılarak; eşikler ve timeout.
- PASS, FAIL veya INCONCLUSIVE ve karar gerekçesi; temizleme sonucu.
- Dayanıklılık ve maliyet ilk sürümde NOT_RUN; bunların geçildiği veya tam güvenlik sağlandığı iddia edilmez.
4. Milestone'lar
M0 — Plan ve ortam incelemesi (tamamlandı, 2026-12-22)
- [x] Proje adı ve amaç belirlendi.
- [x] CLAUDE.md ve bu başlangıç planı hazırlandı.
- [x] VS Code'da repo kökü açıldı ve Claude Code plan modunda çalışıldı.
- [x] Go, Docker, Git, kubectl, Kind ve Kubebuilder durumu sadece sürüm/kurulum kontrolüyle incelendi; disk ve RAM kontrol edildi. Hiçbir cluster'a bağlanılmadı. Bulgular: bölüm 7.
- [x] Go module yolu, desteklenen sürümler ve sandbox yaklaşımı Mert ile kararlaştırıldı; lisans kararı yayına kadar ertelendi. Kararlar: bölüm 5.
- [x] M1 için dosya ağacı, test planı, güvenlik sınırları ve kabul ölçütleri oluşturuldu: bölüm 8.
Çıkış kriteri: Mert, ilk uygulama planını onayladı (2026-12-22). Kod yazılmadı. M1 uygulaması ayrı onay gerektirir.
M1 — Yerel doğrulama çekirdeği: manuel ve otomasyona uygun demo (tamamlandı, 2026-12-22; ayrıntılı plan: bölüm 8)
- [x] Küçük Go demo servisi, container image'ı, bir baseline manifesti ve iki aday patch (A, B).
- [x] Yerel ve ayrı Kind test ortamı; yalnız sentetik veri ve test kaynakları, explicit kubeconfig/context, dış erişim sınırları.
- [x] Baseline önce sağlıklı olmalı; iki aday aynı test prosedüründe değerlendirilir.
- [x] Hedef güvenlik ayarının kontrolü, readiness + anlamlı HTTP smoke testi, hata kayıtları, bounded timeout ve temizleme.
- [x] Gözlenen sonuçları ve nedenlerini JSON/Markdown biçiminde raporla; başarısız altyapı/eksik veri PASS olmasın.
Çıkış kriteri: Komutlar dokümante, deney tekrar edilebilir, gözlenen A=FAIL ve B=PASS (MVP kapsamı), sağlıksız baseline=INCONCLUSIVE; yalnız sahip olunan test kaynakları temizleniyor. Beklenen sonuç farklıysa gerekçesi incelenir ve raporlanır.
M2 — Kubernetes operatörü (tamamlandı, 2026-12-25; ayrıntılı plan: bölüm 9)
- [x] Onaylı module/API group ile ValidationRun CRD'si (controller-gen ile üretiliyor).
- [x] Spec'te deney girdisi ve timeout (hangi deney cluster'ının kullanılacağı kayıtta değil, operatörün ayarında); status'ta phase, conditions, verdict ve evidence referansı.
- [x] Reconciliation durumları: Pending → Baseline → Candidate → Completed; temizleme ayrıca güvenilir biçimde izlenir.
- [x] Deneme kimliği, idempotency, retry/timeout, yarım kalan çalışmanın yeniden başlatılması ve finalizer/temizlik planı.
- [x] İlk doğrulama çekirdeğini operatör üzerinden tetikle. Gereksiz ayrı servis oluşturma; shell/Docker yetkisini controller'a verme.
Çıkış kriteri: Bir CR oluşturarak aynı başarısız ve başarılı deneyler tekrar edilebiliyor; controller restart/reconcile durumunda çift deney oluşturmuyor; testler ve kubectl get/describe ile sonuç görülebiliyor.
M3 — Policy entegrasyonu (tamamlandı, 2026-12-25; ayrıntılı plan: bölüm 10)
- [x] Kyverno bulgularını normalleştir; ilk etapta yalnız seçili policy ve Deployment.
- [x] Hedef ihlalin gerçekten giderildiğini, yeni yasaklı ayar gelmediğini doğrula.
- [x] Tekrarlanabilir farklı güvenlik konfigürasyonu vakaları ekle.
M4 — AI geri bildirim döngüsü
- [ ] Manuel yama yerine sınırlı, sağlayıcıdan bağımsız aday üretimi.
- [ ] Redakte edilmiş hata kanıtıyla revizyon önerisi; strict schema, izinli alanlar, politika kontrolü, maksimum deneme sayısı.
- [ ] Başarısız yamanın güvenlik kontrolünü gevşeterek başarı hilesine dönmesini engelle; AI'nin karar vermemesini test et.
- [ ] Tek turlu ve geri bildirimli yaklaşımları aynı koşullarda karşılaştır; gerçekleşmeyen ölçümü yazma.
M5 — Dayanıklılık ve kaynak etkisi
- [ ] k6 veya eşdeğer kontrollü yük ile baseline/candidate kıyası.
- [ ] İlk chaos senaryosu: yalnız sandbox'a ait pod kaybı ve toparlanma süresi; node/ağ karmaşıklığı sonra.
- [ ] CPU/RAM/istek başına kaynak tüketimi; tekrarlar ve eşikler önceden tanımlanır. OpenCost eklenirse maliyet tahmini ile gerçek faturayı ayır.
- [ ] Güvenlik ve zorunlu üç doğrulama geçidi (işlevsellik, dayanıklılık, kaynak) birlikte geçerse tam-kapsam verdict üret.
M6 — Teslim ve açık kaynak portföy
- [ ] Helm kurulumu ve minimum RBAC. İsteğe bağlı olarak GitHub PR teslimi, ayrı onaylı GitHub yetkisi, production deploy yok.
- [ ] GitOps PR'a manifest diff, gerçek evidence ve sınırlamalar dahil et; stale source/commit kontrolünü planla.
- [ ] README, kurulum, mimari, tekrar edilebilir demo, gerçek benchmark yöntemi, testler ve lisans.
- [ ] CV ve GitHub'da yalnız gerçekleştirilmiş özellikleri/ölçümleri belirt; özgünlük iddialarını ayrıca araştır.
5. Kararlar
Verilen kararlar (2026-12-22; sürümler aynı gün resmi kaynaklardan kontrol edildi):
- Module yolu: github.com/fahrimert/kube-verdict-2. Mert aynı projeyi Codex ile de geliştiriyor ve sonuçları karşılaştıracak; karşılaştırmanın bağımsız kalması için diğer uygulamaya bakılmaz.
- İzolasyon: her çalıştırmada yeni bir Kind cluster, her koşul (baseline, A, B) için yeni namespace. Koşullar aynı node'da kıyaslanır, temizlik tek cluster'ı silmektir.
- Aday biçimi: tek baseline manifesti + strategic merge patch. Image ve diğer alanlar yapısal olarak aynı kalır.
- Go: go.mod içinde go 1.26.0 ve toolchain go1.27.5. controller-runtime 0.25 en az Go 1.26 ister; Go yalnızca son iki ana sürümü desteklediği için 1.28 çıkınca 1.26 destekten düşer.
- Kind: v0.33.0, proje içindeki bin/ klasöründe. Yerleşik NetworkPolicy desteği v0.24 ile geldi; sistemdeki 0.20 yetersiz ama değiştirilmeyecek.
- Node image: kindest/node:v1.36.4@sha256:099e049362a1526b2db71494e1947aae99bd16290d7c895f2b7ea312e3cbfaed. Kind'ın varsayılanı 1.37.0, ancak kurulu kubectl 1.35 yalnızca bir minor farkla destekleniyor.
- Kubernetes kütüphaneleri: client-go ve apimachinery v0.37.x. M2 için hedef Kubebuilder v4.16 ve controller-runtime v0.25 aynı hattı kullanıyor.
- CLI ve testler: standart kütüphane (flag, testing). Lint: golangci-lint v2, bin/ altında sabit sürüm.
- M1 biçimi: yerel Go CLI. Güvenlik kontrolü kendi Go kodumuz; Pod Security Standards readOnlyRootFilesystem ayarını kapsamıyor. Smoke testi API server proxy'siyle, kanıt runs/<run-id>/ altında JSON ve Markdown.

Açık kararlar:
- Open source lisansı: yayına kadar ertelendi; repo herkese açılmadan önce seçilecek. Yayın kararı ayrıca Mert'in onayını gerektirir.
- API group, ilk CRD ismi (ValidationRun geçici öneri), spec ve status sözleşmesi: bölüm 9'da kararlaştırıldı (2026-12-23).
- M2'de kontrol cluster'ı ile deney cluster'ının ayrılması ve deney kubeconfig'inin controller'a verilme yöntemi: bölüm 9'da kararlaştırıldı (2026-12-23).
- AI sağlayıcısı: öneri bölüm 11'de. Ücretli API kullanımı Mert'in açık onayını bekliyor.
- Performans threshold'ları: M5'te seçilecek.
6. İlerleme ve karar kaydı
Tarih	Durum	Karar / kanıt
2026-12-21	M0 taslak	Ad KubeVerdict; repo adı kube-verdict. İlk hedef izole runtime doğrulaması, AI daha sonra. AGENTS.md ve PLANS.md oluşturuldu. Kod/benchmark yok.
2026-12-22	M0 tamamlandı	Salt okunur ortam incelemesi yapıldı, bölüm 5'teki kararlar verildi, M1 planı (bölüm 8) onaylandı. Repo adı kube-verdict-2 oldu. Kod, git deposu, cluster veya benchmark yok.
2026-12-22	M1 adım 1	Demo servisi, image, baseline ve iki patch hazır; unit testler geçti. Geçici Kind cluster'ında birer kez elle denendi: baseline hazır ve smoke başarılı; A çıkış kodu 1 ile kapandı (read-only file system); B hazır ve smoke başarılı. Bunlar elle gözlemdir, KubeVerdict verdict'i değildir.
2026-12-22	Çalışma biçimi	Teknik kararları Claude verir ve sonra anlatır; test ve inceleme birlikte yapılır. Tüm adlar kube-verdict-2 ile başlar.
2026-12-22	M1 adım 2	Patch uygulama, izinli alan kontrolü, güvenlik kontrolü ve verdict kuralları yazıldı; unit test, race ve lint temiz, cluster kullanılmadı. Ek kararlar: emptyDir üst sınırı 64Mi; bellek tabanlı emptyDir yasak; tanınmayan veya harfi yanlış alanlar reddedilir; 128, 137 ve 143 çıkış kodları uygulamanın suçu sayılmaz ve INCONCLUSIVE verir.
2026-12-22	M1 adım 3	Test cluster'ını açma, kimliğini doğrulama, image yükleme ve silme yazıldı; kube-verdict-2 cleanup komutu eklendi. Sahiplik kaydı cluster'dan önce yazılır, kaydı olmayan cluster silinmez. Gerçek Kind testleri geçti: normal kullanım, iptal ve SIGKILL; iki kesinti testi ayrıca beşer kez tekrarlandı, container veya volume kalmadı. Testler kullanıcının kubeconfig'inin ve cluster listesinin değişmediğini de denetliyor.
2026-12-22	M1 adım 4	kube-verdict-2 run komutu: cluster açar, baseline ve adayları sırayla dener, karar verir, evidence.json ve report.md yazar, cluster'ı siler. Gerçek Kind'da gözlenen: A=FAIL (çıkış kodu 1, read-only file system), B=PASS; var olmayan image'da INCONCLUSIVE. Loglarda parola benzeri değerler basit bir desenle gizlenir, bu gerçek sistem logları için yeterli sayılmaz. MVP sınırı: baseline tek replica olmalı. hack/manual-demo.sh kaldırıldı; inceleme için --keep var.
2026-12-22	M1 adım 5	Egress engeli ve deney sırasında kesinti gerçek Kind'da test edildi; README ve docs/example-report.md eklendi, README komutları temiz bir kopyada doğrulandı. Cluster açıp silme testi, aynı yolu kapsayan run testleriyle birleştirildi. M1 kabul ölçütleri karşılandı.
2026-12-23	M2 planı	Operatör planı bölüm 9'a yazıldı. Kod yok, onay bekliyor.
2026-12-23	M2 adım 1	Mert planı onayladı. İki Kind cluster'ı arasında Pod'dan API erişimi denendi ve çalıştı. Deney akışı, durumu saklanabilen kısa adımlara (verify.Step) bölündü; CLI aynı adımları kullanıyor. Namespace'lere sahiplik etiketi eklendi, başkasına ait namespace'e yazılmaz. Geçici API hataları artık süre dolana kadar tekrar deneniyor. e2e denetimi artık cluster listesinin değişmesine değil, testlerin çalıştırdığı Kind komutlarına bakıyor; böylece aynı anda Kind kullanan başka programlar yanlış alarm üretmiyor.
2026-12-24	M2 adım 2	ValidationRun API'si (api/v1alpha1), üretilen CRD (config/crd) ve iki örnek kayıt (demo/validationruns) eklendi. Gerçek API server'a karşı (envtest 1.36.2) test edildi: örnekler demo dosyalarıyla aynı iş yükünü veriyor, geçersiz girdiler ve sonradan spec değişikliği reddediliyor, kullanıcı kayıt oluştururken verdict yazamıyor. API server'ın göremediği hataları (izinsiz veya yanlış yazılmış alan) operatör tarafındaki kontrol yakalıyor. make check artık bu testleri de çalıştırıyor ve make tools gerektiriyor.
2026-12-24	M2 adım 3	Operatör yazıldı (cmd/kube-verdict-2-operator, internal/controller). Her aşama, işi başlamadan status'a yazılır; operatör ölürse oradan devam eder. Testler gerçek API server ve taklit edilen bir deney cluster'ı kullanıyor; bir deneydeki 21 yazmanın her birinden hemen önce operatör öldürüldü, sonuç hiç değişmedi ve her koşul bir kez kuruldu. Ayrıca iki geçici Kind cluster'ında elle denendi (operatör yerel süreç olarak): A=FAIL, B=PASS; iki kez kill -9 sonrası koşul başına tek Pod; operatör kapalıyken silinen kaydın namespace'leri sonradan silindi, başka namespace'e dokunulmadı; deney cluster'ı kapanınca ve image yokken INCONCLUSIVE; işaretsiz cluster'a hiçbir şey yazılmadı. Bu senaryolar adım 5'te otomatik e2e olacak, kabul ölçütleri o zaman işaretlenecek. Elle denemede aynı anda çalışan iki operatörün birbirinin raporunu ezdiği ve checksum'ın tutmadığı görüldü; bu yüzden tek operatör kilidi zorunlu yapıldı. Bedeli: kill -9 sonrası yeni operatör kilidin düşmesini yaklaşık 15 saniye bekler.
2026-12-25	M2 adım 4	install, load-image ve uninstall komutları (internal/install), operatör image'ı ve kurulum manifestleri (config/operator, config/sandbox) eklendi. Operatör Pod olarak, restricted Pod Security ile çalışıyor. Secret okuma yetkisi yok; deney cluster'ının erişim bilgisi Pod'a dosya olarak bağlanıyor. Deney cluster'ında RBAC tek başına yetmedi: her namespace'te Deployment oluşturabilen biri fiilen admindir. Bu yüzden değişiklikleri yalnızca bir deneye ait namespace'lerle sınırlayan bir ValidatingAdmissionPolicy eklendi. Yetkiler gerçek API server'larla test edildi ve gerçek cluster'da operatörün kendi token'ıyla elle denendi. Elle görülen diğer sonuçlar: A=FAIL, B=PASS; deney ortasında öldürülen operatör süreci deneyi sürdürdü (kilit beklemesiyle 21 sn); yarıda hata veren kurulum açtığı cluster'ları sildi; kurulum yaklaşık 40, kaldırma 4 saniye. Kalan sınır: kontrol cluster'ında operatör her namespace'teki ConfigMap'leri okuyup değiştirebilir, çünkü rapor kaydın yanına yazılıyor.
2026-12-25	M2 adım 5	Operatör senaryoları otomatik teste çevrildi (test/e2e/operator_test.go), tek kurulum üzerinde: A=FAIL ve B=PASS (kubectl ile), olmayan image, deney ortasında silinen kayıt, öldürülen operatör, kapanan deney cluster'ı, işaretsiz cluster. Kesinti testleri, olay deney bitmeden gerçekleşmediyse geçmek yerine hata verir. make e2e, CLI ve operatör testlerini aynı anda, en fazla üç cluster ile çalıştırır ve kullanıcının kendi kurulumuyla çakışmaz. README komutları temiz bir kopyada doğrulandı. Testler iki sorun buldu, ikisi de düzeltildi ve gerçek cluster'da ölçüldü: (1) sürekli çöken container'ın logu silinmişse kubelet'in hata cümlesi rapora log diye giriyordu (kararlar doğruydu; önce 24 raporun 3'ü, sonra 40'ın 0'ı); (2) operatör saniyede 5 istekle sınırlı olduğu için aynı anda verilen 40 deney 231 saniye sürüyordu, sınır yükseltilince 33 saniye. M2 kabul ölçütleri karşılandı.
2026-12-25	M3 planı	Kyverno'nun güncel durumu resmi kaynaklardan incelendi ve plan bölüm 10'a yazıldı. Kod yok, hiçbir araç indirilmedi, onay bekliyor.
2026-12-25	M3 adım 1	Mert planı ve CLI kullanımını onayladı. Kyverno CLI v1.20.0 resmi checksum ile doğrulanıp denendi; karar değişmedi. Gerçek demo Pod'larında 20 politika: baseline yalnızca require-ro-rootfs'tan fail, A ve B tamamı pass. Elle değiştirilmiş Pod tanımlarında C, D ve E için beklenen politika sonuçları çıktı (uygulamanın davranışı adım 4'te ölçülecek). İnternetsiz, salt okunur diskli, yetkisiz ve root olmayan bir container'da 1-3 saniyede aynı sonucu verdi. Pod tanımı stdin'den verilebiliyor, geçici dosya gerekmiyor. Tuzak: politika veya Pod dosyası boş ya da eksikse CLI boş çıktı ve çıkış kodu 0 verebiliyor; çıkış kodu 1 ise hem bulgu hem hata demek. Bu yüzden çıkış koduna güvenilmez: beklenen her politikanın, doğru Pod UID'si için sonucu yoksa karar INCONCLUSIVE olur. Cluster'a kurulu Kyverno ile karşılaştırma yapılmadı.
2026-12-25	M3 adım 2	Kyverno'nun cevabını okuyan paket (internal/policy) ve yeni karar kuralları yazıldı. 20 politika kyverno/policies deposunun sabit commit'inden birebir alındı. Rapor yalnızca her politikanın, doğru Pod için, tek ve net bir cevabı varsa kabul ediliyor; 21 bozuk cevap türü testte hata veriyor ve karar INCONCLUSIVE oluyor. Gerçek CLI, demo manifestlerinden ve elle değiştirilmiş halinden üretilen 7 Pod tanımında beklenen bulguları verdi. CLI'a kubeconfig ve ortam değişkenleri verilmiyor. Kodda bilerek bozulan 11 kuralın hepsini testler yakaladı. make check, make lint ve make e2e geçti. Hedef politika henüz komuttan veya ValidationRun'dan seçilemiyor; yeni kurallar bu yüzden gerçek cluster'da uçtan uca denenmedi (adım 3 ve 5).
2026-12-25	M3 adım 3	Hedef politika terminalden (--policy) ve ValidationRun'dan (spec.targetPolicy) seçilebiliyor. Politika sonuçları status'ta (violations, policySet) ve raporda (vaka karşılaştırma tablosu, Kyverno sürümü, politika dosyalarının SHA-256 özeti) görünüyor. Kyverno CLI operatör image'ına eklendi. Gerçek cluster denemesi: terminalde A=FAIL, B=PASS; operatörde yarısı hedefli 12 kaydın hepsi beklenen sonucu 29 saniyede verdi. Denemede bulundu: Kyverno 64 KiB'tan uzun tek satırı sessizce atıyor, bu yüzden büyük Pod'lar boş cevap alıyordu; çok satırlı JSON ile çözüldü. Operatörün bellek sınırı ölçüme göre 256 MiB yapıldı. Bilerek bozulan 6 bağlantı noktasını testler yakaladı. make check, make lint ve make e2e geçti. 'Yeni bulgu' kuralı gerçek cluster'da henüz denenmedi, çünkü izinli yamalar yeni bulgu açamıyor (adım 4, E yaması). Hedef politikalı çalışmanın otomatik e2e testi adım 5'te.
2026-12-25	M3 adım 4	runAsNonRoot hedefi eklendi. Gerçek cluster, terminal ve operatör: C=FAIL (Kubernetes container'ı başlatmıyor), D=PASS (uygulama root yerine 65532 numaralı kullanıcıyla çalıştı), E=FAIL (uygulama çalışıyor ama require-run-as-non-root-user açılıyor). Operatörde ayrıca izinsiz yamaların baştan reddedildiği ve yalnızca bu hedefin namespace'lerinin baseline düzeyinde olduğu görüldü (9 vaka). Rapor artık container'ın hangi kullanıcıyla çalıştığını ve namespace'lerin Pod Security düzeyini de yazıyor. E yaması plandan farklı, nedeni bölüm 10'da. Bilerek bozulan 11 kuralı testler yakaladı. make check, make lint ve make e2e geçti. Not: bir deneme betiğinde kubeconfig verilmediği için kubectl (yalnızca okuyan, --dry-run=client) varsayılan ayarı kullanmaya çalıştı ve hata verdi; ürün kodunda böyle bir yol yok.
2026-12-25	M3 adım 5	Gerçek cluster testlerine Kyverno hedefli çalışmalar eklendi: terminalde C, D, E; operatörde A, B, C, D, E. A ve B hedefsiz olarak da test edilmeye devam ediyor. Hiç cevap vermeyen bir Kyverno ile gerçek cluster denemesi elle yapıldı: INCONCLUSIVE, çıkış kodu 2. make demo artık Kyverno hedefiyle çalışıyor. README ve örnek raporlar güncellendi, README komutları temiz bir kopyada denendi. make check, make lint ve make e2e geçti. M3 kapandı.
2026-12-25	M4 planı	Claude API ve Ollama'nın güncel durumu resmi kaynaklardan incelendi ve plan bölüm 11'e yazıldı. Kod yok, hiçbir araç veya model indirilmedi, AI servisine istek gönderilmedi; onay ve sağlayıcı seçimi bekliyor.
2026-12-26	M4 adım 2	Mert planla devam edilmesini istedi; ücretli API için ayrıca açık onay beklendiğinden AI servisine istek gönderilmedi ve AI gerektirmeyen adım öne alındı. internal/suggest yazıldı: AI'ye giden metin, katı cevap okuma, alanlardan yama üretme, kayıtlı cevap okuyan sahte sağlayıcı. İzin listesi /tmp dışındaki yazılabilir klasörlere genişledi. Ortam değişkeni değerleri ve IPv4 adresleri AI'ye giden metinden siliniyor; 4 karakterden kısa değerler ve izinli klasör adı olan değerler kalıyor. Henüz komuta bağlı değil. make check, lint ve gerçek cluster testleri geçti.
2026-12-26	M4 adım 3	propose komutu ve deneme döngüsü yazıldı; cevaplar elle yazılmış bir dosyadan okunuyor, AI servisine istek gönderilmedi. Demo'nun /var/cache/demo altına yazan sürümü eklendi (demo-v2; adı bilerek ipucu vermiyor). Gerçek cluster: /tmp tahmini FAIL, logdaki klasörü kullanan öneri PASS. Güvenlik ayarını bırakan, yasak klasör isteyen, hedefi düzeltmeyen ve yeni bulgu açan öneriler gerçek cluster testinde PASS alamıyor. Geçersiz container adı deneme sayılan bir ret olarak ele alınıyor. make check, lint ve gerçek cluster testleri geçti.
Bir sonraki iş: M4 adım 1 ve 4 (gerçek AI). Bunun için AI sağlayıcısı seçilmeli.

7. Ortam bulguları (2026-12-22, salt okunur)
- Ubuntu 24.04, 16 çekirdek, 30 GB RAM (22 GB kullanılabilir), 24 GB boş disk (%88 dolu). Docker verisi ayrı bir bölümde (/mnt/data, 14 GB boş). Tek node'lu Kind için yeterli; iki disk de izlenmeli.
- Docker 29.2.1 (containerd image store), Go 1.22.2 (GOTOOLCHAIN=auto), Kind 0.20.0, kubectl 1.35.12, Helm, Git, gh ve make kurulu. Kubebuilder ve golangci-lint kurulu değil; Kubebuilder M2'ye kadar gerekmiyor.
- Aktif kubectl context'i bir staging cluster'ı gösteriyor ve Kind varsayılan olarak ~/.kube/config dosyasını değiştiriyor. Runner bu dosyayı kullanmamalı.
- Makinede bu projeye ait olmayan, durmuş bir Kind cluster'ı ve çalışan başka container'lar var; bunlara dokunulmaz.

8. M1 uygulama planı (tamamlandı)
Mimari: kube-verdict-2 run ve kube-verdict-2 cleanup --run-id komutları olan yerel bir Go CLI. Kind ve Docker'ı alt süreç olarak yalnızca CLI çağırır. Doğrulama çekirdeği bir rest.Config alır; M2'de controller aynı çekirdeği Docker yetkisi olmadan kullanır.

Dosya ağacı:
- go.mod, Makefile, .gitignore (bin/, runs/)
- cmd/kube-verdict-2/main.go: CLI, sinyal yönetimi, çıkış kodları
- internal/sandbox/: Kind yaşam döngüsü, kubeconfig, sahiplik, image yükleme
- internal/candidate/: patch uygulama, izinli alan kontrolü
- internal/check/: readOnlyRootFilesystem ve smoke kontrolleri
- internal/verify/: deney akışı ve verdict kuralları
- internal/evidence/: JSON kanıt ve Markdown rapor
- demo/app/: demo HTTP servisi ve Dockerfile
- demo/manifests/: baseline.yaml, service.yaml, patch-a.yaml, patch-b.yaml
- test/e2e/: build tag'li gerçek Kind testleri

Demo uygulaması: açılışta /tmp altına dosya yazar, yazamazsa hata koduyla çıkar. /smoke?nonce=X değeri /tmp'ye yazıp geri okur ve döndürür. Distroless, non-root, sentetik veri.

Akış: ön kontrol → cluster → image yükleme → baseline → A → B → kanıt → temizlik. Baseline sağlıksızsa adaylar çalıştırılmaz. Her koşulda Pod cluster'dan geri okunur ve patch'in uygulandığı doğrulanır.

Verdict kuralları:
- PASS (yalnızca MVP kontrolleri): güvenlik kontrolü, readiness ve smoke geçti; kanıt tam.
- FAIL: baseline sağlıklı ve container hata koduyla çıktı, smoke hatalı yanıt verdi veya aday hedef ihlali gidermedi.
- INCONCLUSIVE: baseline sağlıksız; image, scheduling veya API hatası; nedeni kanıtlanamayan timeout; eksik kanıt.
- İzinli olmayan alanı değiştiren patch çalıştırılmadan reddedilir. İzinli alanlar: container readOnlyRootFilesystem, /tmp mount'u ve sizeLimit içeren emptyDir.
- Çıkış kodları: 0 = tüm adaylar PASS, 1 = en az bir FAIL, 2 = INCONCLUSIVE veya altyapı hatası.

Kanıt: run ID, zamanlar, araç/node sürümleri, image kimliği, manifest ve patch SHA-256, kontrol sonuçları, Pod durumu, sınırlı log/olay kesiti, verdict gerekçesi, temizlik sonucu. Dayanıklılık ve maliyet NOT_RUN.

Güvenlik sınırları:
- Runner ~/.kube/config ve KUBECONFIG okumaz; Kind'ın create ve delete komutlarına çalıştırmaya özel --kubeconfig verilir.
- İlk yazmadan önce API adresinin loopback ve context'in kind-kube-verdict-2-<run-id> olduğu doğrulanır; değilse durulur.
- Yalnızca sahiplik kaydı bulunan kube-verdict-2-<run-id> cluster'ı silinir.
- Namespace'lerde Pod Security restricted, varsayılan egress engeli ve kapalı service account token'ı.
- Tüm adımlar timeout'lu; Ctrl-C sonrası temizlik ayrı bir context ile tamamlanır.
- Kind node'ları ayrıcalıklıdır ve host kernel'ini paylaşır; güvenilmeyen kod için sandbox olduğu iddia edilmez.

Adımlar:
- [x] 1. Demo uygulaması, image ve image yükleme denemesi (en riskli nokta önce).
- [x] 2. Saf mantık: patch, allowlist, güvenlik kontrolü, verdict; tablo tabanlı testler.
- [x] 3. Sandbox yaşam döngüsü, sahiplik ve temizlik.
- [x] 4. Deney akışı, smoke testi ve kanıt raporu.
- [x] 5. E2E testleri ve kullanım dokümanı.

Kabul ölçütleri (bölüm 4'teki M1 çıkış kriterine ek):
- [x] gofmt, go vet, lint, go test -race ./... ve build temiz.
- [x] Gerçek çalıştırmada A=FAIL (salt okunur dosya sistemi kanıtıyla) ve B=PASS. Farklıysa sonuç olduğu gibi raporlanır.
- [x] Var olmayan image'lı baseline INCONCLUSIVE verir.
- [x] Egress engeli Pod'dan Pod'a pozitif ve negatif kontrolle gösterilir.
- [x] ~/.kube/config özeti çalıştırma öncesi ve sonrası aynı; oluşturma ve silme komutları yalnızca kendi cluster'larımızı hedefliyor (2026-12-23'te cluster listesi karşılaştırmasının yerini aldı).
- [x] Yarıda kesilen çalıştırmadan sonra yalnızca o çalıştırmanın kaynakları temizlenir.
- [x] Bağımsız testler paralel çalışır; Kind e2e testleri aynı anda en fazla iki cluster kullanır.

Riskler ve varsayımlar:
- Image yükleme: Docker'ın containerd image store'u ile kind load docker-image sorunlu (kind issue #3795). Tek platformlu docker save + kind load image-archive 2026-12-22'de bu makinede denendi ve çalıştı.
- NetworkPolicy 2026-12-22'de e2e'de ölçüldü: Pod'dan Pod'a bağlantı kural varken kesiliyor, kural silinince açılıyor. Pod'un ilk saniyeleri ve cluster dışına erişim ayrıca ölçülmedi.
- Kind, cluster silinse de paylaşılan "kind" Docker ağını bırakır. Sahipliği bize özel olmadığı için silinmez.
- Varsayım: Docker'ın kullandığı diskte 5 GB'tan az yer varsa ön kontrol durur; timeout cluster için 3 dakika, koşul başına 90 saniye. Ölçümle ayarlanır.

9. M2 uygulama planı (tamamlandı 2026-12-25)
Hedef: Deneyi terminal yerine Kubernetes'ten başlatmak. Kullanıcı bir ValidationRun kaydı oluşturur, operatör deneyi yürütür, sonucu aynı kaydın status alanına yazar.

Mimari:
- İki yerel Kind cluster'ı: kontrol cluster'ında operatör ve ValidationRun kayıtları, deney cluster'ında yalnızca denenen uygulamalar.
- Cluster'ları ve image yüklemeyi yine yerel CLI yapar. Operatörün Docker erişimi yoktur, bu yüzden deney başına yeni cluster açamaz.
- M1'den fark: deney cluster'ı kalıcıdır, her deney kendi yeni namespace'ini alır ve bitince silinir. CLI'daki run komutu deney başına yeni cluster açmaya devam eder.

Kararlar ve gerekçeleri:
- API: kube-verdict-2.fahrimert.github.io/v1alpha1, kind ValidationRun. Grup adı, sahibi belli bir alan adına dayanır.
- Bir ValidationRun tek yamayı dener. Böylece kubectl get çıktısında her satırın tek bir kararı olur; A ve B iki ayrı kayıttır.
- Spec: baseline Deployment, Service, patch ve timeout. Oluşturulduktan sonra değiştirilemez; değişen girdi yeni kayıt demektir.
- Status: phase, conditions, verdict, reason ve kanıt ConfigMap'inin adı. Kanıt ConfigMap'i kayda aittir ve onunla birlikte silinir.
- Aşamalar: Pending → Baseline → Candidate → Completed. Her reconcile kısa bir iş yapıp durumu kaydeder, uzun beklemez. Operatör yeniden başlarsa status ve cluster'daki kaynaklardan devam eder.
- Çift deneyi önleme: namespace adı kaydın UID'sinden türetilir. Var olan namespace yalnızca aynı UID etiketini taşıyorsa kullanılır, aksi halde durulur.
- Temizlik: finalizer, kayıt silinse bile önce o deneye ait namespace'leri siler.
- Deney cluster'ı kimliği: kurulumda bırakılan bir işaret kontrol edilir; işaret yoksa veya uyuşmuyorsa operatör hiçbir şey oluşturmaz.
- Yetki: operatör kontrol cluster'ında yalnızca kendi kayıtlarına, kanıt ConfigMap'lerine ve tek bir Secret'a; deney cluster'ında admin yerine kısıtlı bir service account'a sahiptir.
- Araçlar: controller-runtime v0.25.3, controller-tools v0.22.0, envtest v1.36.2 (2026-12-23'te resmi kaynaklardan kontrol edildi). Kubebuilder düzeni geçici bir klasörde üretilip gereken dosyalar alınır, çünkü kubebuilder init var olan Makefile nedeniyle bu repo'da çalışmaz.

Adımlar:
- [x] 1. En riskli nokta: kontrol cluster'ındaki bir Pod'dan deney cluster'ına erişim denemesi. M1 deney akışını, davranışını değiştirmeden kısa adımlara bölme.
- [x] 2. ValidationRun tanımı ve girdi doğrulaması; gerçek API server ile test (envtest).
- [x] 3. Operatörün kendisi: aşamalar, kanıt, finalizer, yeniden başlatma testleri.
- [x] 4. Kurulum: iki cluster'ı hazırlayan ve kaldıran komutlar, kısıtlı yetkiler, operatör image'ı.
- [x] 5. Uçtan uca testler ve README.

Kabul ölçütleri:
- [x] kubectl apply ile A kaydı FAIL, B kaydı PASS olur; sonuç kubectl get ve describe ile görülür.
- [x] Operatör deney ortasında öldürülünce deney kaldığı yerden sürer, ikinci bir deney oluşmaz.
- [x] Deney ortasında kayıt silinince deneye ait namespace'ler silinir, başka kaynak etkilenmez.
- [x] Deney cluster'ı erişilemez veya image eksikse sonuç INCONCLUSIVE olur.
- [x] İşaretsiz bir cluster'a hiçbir şey yazılmaz.
- [x] Operatör Docker'a erişemez; yetkileri testle gösterilir.
- [x] M1 komutları ve testleri aynı sonuçları verir.

Riskler:
- Pod'dan diğer Kind cluster'ına erişim Docker ağına ve DNS'e bağlıdır. 2026-12-23'te bu makinede denendi: "kind get kubeconfig --internal" adresiyle çalıştı, deney cluster'ı yeniden başlatıldıktan sonra da. 2026-12-25'te bilgisayar yeniden başlayınca iki cluster'ın IP'leri yer değiştirdi ve operatör çalışmayı sürdürdü (tek gözlem).
- Kalıcı deney cluster'ı deneyler arasında daha zayıf ayrım sağlar: node ve image önbelleği ortaktır. Aynı anda çalışan deneyler birbirini yavaşlatabilir; bu FAIL değil INCONCLUSIVE üretmelidir.
- Deney cluster'ı kalıcı olarak yok olursa finalizer kaydın silinmesini bekletir. Çıkış yolu: CleanedUp koşulundaki mesaj nedeni ve elle kaldırılacak finalizer'ı söyler; operatör kendiliğinden vazgeçmez.
- Kapsam dışı: Helm paketi, uzak cluster'lar, Kyverno, AI.

10. M3 uygulama planı (tamamlandı 2026-12-25)
Hedef: Güvenlik sorununu bizim yazdığımız tek kontrol yerine Kyverno bulsun. KubeVerdict de yamanın iki şeyi yaptığını kanıtlasın: seçilen Kyverno bulgusu gerçekten kapandı ve yama yeni bir bulgu açmadı. Uygulamanın hâlâ çalıştığı bugünkü gibi ölçülür.

Bugün ve M3 sonrası:
- Bugün: tek soru var, readOnlyRootFilesystem açık mı? Cevabı kendi kodumuz veriyor.
- M3 sonrası: kullanıcı hangi Kyverno politikasını hedeflediğini yazar (ör. require-ro-rootfs). Araç yamasız ve yamalı canlı Pod'u aynı politika setiyle değerlendirir ve sonuçları karşılaştırır.

Kontrol edilen bilgiler (2026-12-25, resmi depo ve belgeler):
- Güncel kararlı sürüm Kyverno v1.20.0; desteklediği Kubernetes 1.34-1.37, bizimki 1.36. v1.21'in tahmini tarihi Şubat 2027.
- Eski ClusterPolicy türü v1.20'de kaldırıldı. Yeni tür policies.kyverno.io/v1 ValidatingPolicy; hazır politikalar bu türde (kyverno/policies, Apache-2.0).
- Cluster içindeki Kyverno sonuçları PolicyReport (wgpolicyk8s.io/v1alpha2) olarak yazar. CLI cluster kurmadan rapor üretir (kyverno apply --policy-report), ama v1.20.0 bunu openreports.io/v1alpha1 ClusterReport biçiminde veriyor (adım 1'de görüldü). Sonuç değerleri aynı: pass, fail, warn, error, skip.

Karar: Kyverno'yu cluster'a kurmak yerine resmi Kyverno CLI'ı kullanmak. Canlı Pod cluster'dan okunur, CLI onu sabitlenmiş politikalarla değerlendirir.
- Neden: sonuç hemen gelir, cluster içi raporu beklemek ve "rapor henüz gelmedi" durumunu yönetmek gerekmez. Hem terminal komutu hem operatör aynı yolu kullanır. Her deneyde Kyverno kurmak gerekmez, deney cluster'ında ek yetkili bileşen olmaz.
- Alternatif: Kyverno'yu deney cluster'ına kurup PolicyReport beklemek. Gerçek kullanıma daha yakın, ama daha ağır ve sonuç gecikmeli. Adım 1'deki deneme CLI'ı elerse buna dönülür.
- Reddedilen: politikaları kendi kodumuzla yorumlamak. Kyverno ile aynı sonucu vereceği garanti edilemez.

Karar kuralları (var olanlara ek):
- Baseline hedef politikadan fail almıyorsa düzeltilecek bir şey yoktur: INCONCLUSIVE.
- Adayda hedef politika hâlâ fail ise: FAIL.
- Baseline'da pass olan başka bir politika adayda fail olduysa, yama yeni bir sorun açmıştır: FAIL, politikanın adıyla.
- Baseline'da zaten fail olan diğer politikalar rapora yazılır, karara etki etmez.
- error, eksik sonuç, bilinmeyen politika, CLI hatası veya zaman aşımı: INCONCLUSIVE, asla PASS değil.

İkinci deney vakası, runAsNonRoot: Demo'nun root ile çalışan bir sürümü kullanılır. Beklenen sonuçlar (hipotez, ölçüm değil):
- C: yalnızca runAsNonRoot: true. Container hiç başlamaz: FAIL.
- D: runAsNonRoot: true ve root olmayan bir kullanıcı numarası. Uygulama çalışır: PASS.
- E: container'ı D gibi düzelten ama Pod'un varsayılan kullanıcısını root yapan yama. Uygulama çalışır, hedef kapanır, yeni bulgu açılır: FAIL.
  (İlk planda E, salt okunur diski düzeltip kullanıcıyı root yapan yamaydı. O hedefte deney namespace'i restricted olduğu için Kubernetes runAsUser: 0 isteyen Pod'u hiç oluşturmuyor. Güvenlik sınırını genişletmek yerine E, runAsNonRoot hedefine uyarlandı.)

Politikalar: kyverno/policies deposundan tek bir commit'e sabitlenmiş, repo içinde duran dosyalar. Hedef olarak require-ro-rootfs ve require-run-as-nonroot; yeni sorunları yakalamak için Pod Security baseline ve restricted setleri. Kullanıcının kendi politikası bu aşamada kabul edilmez, çünkü Kyverno politikaları dışarıya istek yapabilir.

Adımlar:
- [x] 1. En riskli nokta: Kyverno CLI'ı operatör Pod'unun koşullarında dene (salt okunur disk, bellek sınırı, internetsiz). Doğru sonuç veriyor mu, süresi ve belleği ne kadar ölç. Ürün kodu yok.
- [x] 2. Kyverno sonucunu okuyup sadeleştiren kod (internal/policy) ve yeni karar kuralları (internal/verify); birim testleri ve gerçek CLI ile testler. make tools artık Kyverno CLI'ı da checksum doğrulayarak indiriyor.
- [x] 3. Terminal komutuna (--policy) ve ValidationRun'a (spec.targetPolicy) hedef politika seçimi; bulgular status'ta ve raporda; Kyverno CLI operatör image'ında. Şimdilik tek hedef require-ro-rootfs, çünkü izinli yamalar yalnızca onu düzeltebilir. Baseline ile aday farklı politika setiyle değerlendirildiyse karar INCONCLUSIVE.
- [x] 4. runAsNonRoot vakası: root ile çalışan demo image'ı (demo-root), bu hedefte runAsNonRoot ve runAsUser yamalarına izin, C, D ve E yamaları, make demo-nonroot.
- [x] 5. Uçtan uca testler, C, D ve E için örnek ValidationRun kayıtları, README ve iki örnek rapor.

Kabul ölçütleri:
- [x] A ve B yamaları, hedef Kyverno politikası üzerinden yine FAIL ve PASS alır.
- [x] C, D ve E yamaları gerçek cluster'da denenir; sonuç beklenenden farklıysa olduğu gibi raporlanır.
- [x] Rapor, hedef bulgunun önceki ve sonraki halini, Kyverno sürümünü ve politika dosyalarının SHA-256 özetini içerir.
- [x] Kyverno çalışmazsa veya sonuç eksikse karar INCONCLUSIVE olur.
- [x] Hedef belirtmeyen eski komutlar ve kayıtlar aynı sonucu verir.
- [x] M1 ve M2 testleri geçer.

Riskler:
- Kyverno CLI açılınca 249 MB, operatör image'ı buna göre büyüdü. Operatörde aynı anda tek Kyverno çalışır ve bellek sınırı 256 MiB. Ölçülen zirve: 12 kayıtla 88 MiB, her biri yaklaşık 900 KB'lık dört Pod ile 175 MiB.
- Kyverno CLI 64 KiB'tan uzun tek satırı hata vermeden atıyor. Pod bu yüzden çok satırlı JSON olarak veriliyor. Tek bir alanı 64 KiB'ı aşan Pod değerlendirilemez ve INCONCLUSIVE olur.
- Root ile çalışan demo, deney namespace'inde bugünkü restricted yerine baseline Pod Security düzeyi ister. Ayrıcalıklı container ve host erişimi yine yasak kalır, ama koruma zayıflar. Bu yalnızca runAsNonRoot hedefli deneylerde açılır; deney cluster'ındaki kural operatöre başka hedefte baseline düzeyine, hiçbir hedefte privileged düzeyine izin vermez. Hedef etiketini operatör kendisi yazar, yani bu kural hataya karşı korur, ele geçirilmiş operatöre karşı değil.
- Container'ın hiç başlamaması yalnızca kubelet'in bilinen üç "root olamaz" mesajından biri varsa FAIL. Aynı hata kodu eksik ConfigMap'te de çıkıyor; tanınmayan her mesaj INCONCLUSIVE kalır. Mesajlar Kubernetes 1.36.4'te doğrulandı, sürüm yükseltilince yeniden bakılmalı.
- Kyverno yaklaşık üç ayda bir sürüm çıkarıyor. Sürüm ve politikalar birlikte sabitlenir, birlikte güncellenir.
- Kapsam dışı: gerçek cluster'dan PolicyReport okumak, kullanıcının kendi politikaları, politika üretmek, AI.

11. M4 uygulama planı (onaylandı 2026-12-26, sağlayıcı seçimi bekliyor)
Hedef: Yamayı insan yerine yapay zekâ (AI) yazsın. Yama başarısız olursa AI gerçek hata kanıtını görsün ve yeni bir öneri versin. Kararı yine test motoru verir; AI yalnızca öneri yapar.

Bugün ve M4 sonrası:
- Bugün: yamayı kullanıcı yazıp verir, araç dener ve karar verir.
- M4 sonrası: kullanıcı yalnızca manifesti ve hedef politikayı verir. Akış:
  baseline sağlıklı mı -> AI öneri yazar -> izin kontrolü -> test cluster'ında dene -> karar
  Karar FAIL ise kanıt AI'ye gider ve yeni öneri istenir (en fazla 3 deneme). PASS gelirse durulur.
- Bulunan yama yalnızca dosyaya yazılır (runs/<run-id>/ altında). Hiçbir yere otomatik uygulanmaz.

Kontrol edilen bilgiler (2026-12-25, resmi belgeler ve bu makine):
- Claude API: istenen JSON şemasına uyan cevap verebiliyor (output_config.format). Yine de red, token sınırı veya şemaya uymama durumunda cevap kullanılamaz; durma nedeni her cevapta kontrol edilmeli.
- Fiyat (1 milyon token, giriş / çıkış): Claude Opus 5.6 4 / 20 dolar, Sonnet 5.6 2 / 10 dolar, Haiku 5.5 0,10 / 0,50 dolar. Ücretsiz katman yok, en az 5 dolarlık kredi alınıyor. Max, Ultra ve Team abonelikleri aylık API kredisi içeriyor.
- Resmi Go SDK'sı v2.27.0, en az Go 1.25 istiyor; projeyle uyumlu.
- Ollama (yerel, ücretsiz) da JSON şeması kabul ediyor. Bu makinede 0.13.5 kurulu ama çalışmıyor ve kullanıcının klasöründe model yok; güncel sürüm 0.40.26. Ekran kartı 8 GB, boş disk 26 GB.

Kararlar:
- AI serbest YAML yazmaz. Yalnızca şu alanları doldurur: hangi container, salt okunur disk açılsın mı, hangi klasörler yazılabilir olsun, root olmayan kullanıcı ve numarası, kısa gerekçe, "çözüm bulamadım". Yamayı bu alanlardan bizim kodumuz üretir. Böylece AI ayrıcalıklı container veya host klasörü gibi bir şeyi isteyemez.
  Reddedilen: AI'den serbest yama metni almak. Daha esnek, ama gereksiz yere geniş bir kapı açar.
- Üretilen yama, elle yazılan yamalarla aynı kapılardan geçer: izinli alan kontrolü, Kyverno, çalışma testi.
- Sağlayıcı küçük bir arayüzün arkasında durur. Testler, önceden kaydedilmiş cevapları okuyan sahte bir sağlayıcı kullanır; böylece internet, anahtar ve para gerekmez.
- Gerçek sağlayıcı önerisi: Claude API, model claude-opus-5-6. Bu model 30 günlük veri saklama gerektirir; gönderilen her şey sentetiktir. Red durumunda başka modele geçiş kapalı tutulur, yoksa ölçümde hangi modelin cevap verdiği karışır.
  Alternatif: Ollama ile yerel model. Ücretsiz ve veri makineden çıkmaz. Ama Ollama'nın güncellenmesi ve birkaç GB model indirilmesi gerekir, 8 GB'a sığan küçük modellerin yama kalitesi bilinmiyor.
  Reddedilen: Claude Code'u alt program olarak çağırmak. Dosya ve shell araçları olan bir ajan; AI'ye shell vermeme kuralına uymuyor.
- Yalnızca terminal komutu (kube-verdict-2 propose). Operatörde AI yok: anahtarın cluster'a konması ve operatöre internet erişimi verilmesi gerekirdi.

AI'ye ne gider, ne gitmez:
- Gider: container adı, image adı, portlar, güvenlik ayarları, bağlı klasörler, hedef politikanın mesajı, önceki öneriler ve sonuçları, gizlenmiş ve kısaltılmış log ile olaylar.
- Gitmez: ortam değişkeni değerleri, kubeconfig, Secret, cluster adresi, dosya sistemi. AI'nin çağırabileceği hiçbir araç yok.
- Gönderilen metnin tamamı runs/<run-id>/ altına yazılır, kullanıcı ne gittiğini görebilir.
- API anahtarı yalnızca ortamdan okunur; rapora, loga ve kind gibi alt programlara geçmez. ANTHROPIC_ ile başlayan değişkenler kind ve docker'a verilmiyor (adım 2).
- Loglar güvenilmeyen veridir. Logun içinde AI'ye yazılmış bir talimat olabilir; en kötü sonucu kötü bir öneridir, o da aynı kapılardan geçer.

Karar kuralları (var olanlara ek):
- Baseline sağlıksızsa AI hiç çağrılmaz: INCONCLUSIVE.
- İzin kontrolünden geçmeyen öneri cluster'a gitmez, deneme sayılır, nedeni AI'ye bildirilir.
- Daha önce denenmiş önerinin aynısı yeniden çalıştırılmaz, deneme sayılır.
- Bir deneme INCONCLUSIVE ise döngü durur. Altyapı hatası AI'ye "yaman bozuk" diye bildirilmez.
- AI'ye ulaşılamıyor, reddediyor veya geçersiz cevap veriyorsa: INCONCLUSIVE.
- AI "çözüm bulamadım" derse veya deneme hakkı biterse sonuç "geçen yama yok"; asla PASS değil.
- AI'nin gerekçe metni rapora "doğrulanmamış" etiketiyle yazılır, karara etki etmez.
- Sınırlar: varsayılan 3, en fazla 5 deneme; her AI isteğinde süre ve token sınırı; çalışma başına toplam token sınırı. Kesin sayılar adım 1'de ölçümle seçilir.

Kapsam değişikliği, yazılabilir klasörler: Bugün yalnızca /tmp'ye boş klasör bağlanabiliyor. AI /tmp'yi ilk denemede tahmin edebilir, o zaman geri bildirimin işe yarayıp yaramadığı ölçülemez. Bu yüzden:
- Demo'nun /var/cache altında bir klasöre yazan sürümü eklenir. Manifest bunu söylemez, ama hata logu söyler.
- İzin listesi /tmp'ye ek olarak /var/tmp, /var/cache, /var/lib, /var/log ve /run altını kapsar. Servis hesabı ve Secret klasörleri ile zaten bağlı klasörler yasak kalır. Boyut sınırı (64Mi) değişmez, bir yama en fazla 4 yeni klasör ekleyebilir. Kural elle yazılan yamalar ve operatör için de geçerli olur.

Karşılaştırma: 3 vaka (/tmp, /var/cache, root kullanıcı), her biri 5 tekrar, aynı model ve ayarlar:
- Tek tur: ilk önerinin başarı oranı.
- Kanıtsız tekrar: en fazla 3 öneri, ama AI yalnızca "olmadı" bilgisini alır.
- Kanıtlı tekrar: en fazla 3 öneri, AI hata kanıtını görür.
Ortadaki kol, başarının kanıttan mı yoksa yalnızca tekrar denemekten mi geldiğini ayırır. Fark çıkmazsa rapora öyle yazılır. 5 tekrar küçük bir örneklemdir, genel bir iddia için yetmez.

Tahmini harcama (varsayım, ölçüm değil): istek başına yaklaşık 3.000 giriş ve 2.000 çıkış token'ı, yani Opus 5.6 ile yaklaşık 0,05 dolar. Karşılaştırma en fazla 90 istek, yaklaşık 4,7 dolar; vakalar erken PASS alırsa daha az. Adım 1'de gerçek maliyet ölçülür; toplam 5 doları aşacak gibiyse durulur ve Mert'e sorulur.

Adımlar:
- [ ] 1. En riskli nokta: seçilen AI'ye üç vakayı elle sor. Cevaplar şemaya uyuyor mu, işe yarıyor mu, süre ve maliyet ne? Ürün kodu yok. (Sağlayıcı seçilince yapılacak; 2. adım AI gerektirmediği için öne alındı.)
- [x] 2. Öneri paketi (internal/suggest): AI'ye giden metin, cevabı katı okuma, alanlardan yama üretme, sahte sağlayıcı; izin listesine yeni klasörler; birim testleri.
- [x] 3. kube-verdict-2 propose komutu ve deneme döngüsü, sahte sağlayıcıyla gerçek cluster'da; /var/cache demosu; hile testleri.
- [ ] 4. Gerçek sağlayıcı, sınırlar, rapora AI bölümü (model, her deneme, token sayısı, gönderilen metnin SHA-256 özeti).
- [ ] 5. Karşılaştırma ölçümü, uçtan uca testler, README ve örnek rapor.

Kabul ölçütleri:
- [x] Sahte sağlayıcıyla: ilk öneri FAIL, kanıttan sonraki öneri PASS alır; gerçek cluster'da görülür.
- [x] Hile testleri PASS alamaz: güvenlik ayarını ikinci denemede geri alan öneri, hedefi hiç düzeltmeyen öneri, yeni bulgu açan öneri, "PASS" yazan gerekçe, şemada olmayan alan, yasak klasör, talimat içeren log.
- [ ] Deneme, süre ve token sınırları testle gösterilir; sınır dolunca sonuç PASS olmaz.
- [ ] API anahtarı ve ortam değişkeni değerleri; raporda, gönderilen metinde ve alt programlarda görünmez (testle).
- [ ] En az bir vaka gerçek AI ile baştan sona çalışır; sonuç ne ise o raporlanır.
- [ ] Karşılaştırma tablosu yalnızca gerçekten yapılan çalışmaların sayılarını içerir.
- [ ] make check ve make e2e anahtarsız ve internetteki AI'ye bağlanmadan geçer; M1, M2 ve M3 sonuçları değişmez.

Riskler:
- AI cevapları her seferinde aynı olmaz. Sonuçlar model adı, tarih ve tekrar sayısıyla yazılır.
- Boş klasör bağlamak, image'da o yolda duran dosyaları gizler ve yazılan veri Pod silinince kaybolur. Test bunu ancak uygulama o dosyalara ihtiyaç duyuyorsa yakalar; rapor bu uyarıyı içerir.
- Log gizleme yalnızca yaygın kalıpları yakalar. Bu yüzden M4 de yalnızca sentetik uygulamalarla kullanılır; gerçek sistem loglarını dış servise göndermek için yeterli değildir.
- SDK yeni bir bağımlılık getirir. Yalnızca terminal komutunda kullanılır, operatör image'ına girmez.
- Kapsam dışı: operatörde AI, AI'nin test veya politika yazması, yeni güvenlik hedefleri, PR açma, birden fazla gerçek sağlayıcı.
