KubeVerdict — Claude Code çalışma talimatları
Proje bağlamı
KubeVerdict, Kubernetes manifestlerindeki güvenlik sorunları için önerilen yamaları izole test ortamlarında doğrulayan açık kaynak bir operatör projesidir. İlk fikir "Kanıtlı Yama", eski çalışma adı PatchProof'tur. Repo adı: kube-verdict-2.

Misyon: Güvenlik düzeltmesinin yalnızca statik olarak doğru olmasına değil, test edilen koşullarda uygulamayı bozmamasına dair kanıt üretmek. Uzun vadede mevcut tarayıcılara bağlanmak, AI ile aday yamayı revize etmek, dayanıklılık ve kaynak maliyeti değişimini ölçmek, insan onayına bağlı GitOps PR'ı hazırlamak.

Durum: Henüz uygulama kodu, deney veya gerçek benchmark sonucu yok. Yol haritası ve kararların kaynağı PLANS.md dosyasıdır. Tasarım önerilerini tamamlanmış özellikler gibi anlatma.
Benimle nasıl çalışmalısın?
- Proje sahibi Mert, DevOps/Kubernetes tecrübesine sahip. Amacı Go yazmayı öğrenmek değil; projenin yapılması, neyin nasıl çalıştığını anlamak ve başkasına anlatabilmek. Türkçe ve anlaşılır iletişim kur. Go dersi verme, Kubernetes temellerini gereksiz tekrar etme.
- Her adımdan sonra ne yapıldığını, neden yapıldığını ve nasıl görülebileceğini sade biçimde anlat; sonra birlikte test edip incele. Adım sonu raporunun sırası: tamamlanan adım ve commit linki, ne geliştirildi (akış varsa küçük şema), gerçek test sonuçları tablosu, öne çıkan sonuç ve anlamı, incelenecek dosyalar, kendin dene komutları, ilerleme listesi, henüz yapılmayanlar.
- İsim çakışmasını önle: repo, module, CLI, cluster, image, namespace ve label adlarında kube-verdict-2 kullan. Codex ile yapılan ayrı kube-verdict projesine ve kaynaklarına dokunma.
- Her oturumun başında bu dosyayı ve PLANS.md dosyasını oku. Repo durumunu incele; uygulanmış kod ile planı ayır.
- Varsayılan yaklaşım planlama ve küçük adımlardır. Bir milestone başlamadan önce hedefi, dosyaları, yaklaşımı, alternatifleri, riskleri ve kabul ölçütünü açıkla.
- Plan modundayken uygulama kodu veya konfigürasyon yazma, bağımlılık indirme, cluster yaratma ya da değiştirme. Sadece mevcut durumu incele ve plan öner. Onay gelmeden implementasyona başlama.
- Yalnızca açıkça onaylanan milestone'u uygula. Tek seferde bütün projeyi üretme. Önemli parçaların ne işe yaradığını iş bittikten sonra anlat.
- Araştırma gerektiğinde resmi dokümantasyona öncelik ver. Sürüm, API ve araç seçimini ancak doğruladıktan sonra kesinleştir; eksik bilgiyi varsayım olarak etiketle.
- Teknik kararları kendin ver ve gerekçesini kısaca açıkla; çok sayıda teknik soru sorma. Lisans ve uygulama kapsamı değişikliği için onay iste.
- Her tamamlanan adımın sonunda, testler geçtikten sonra commit yap ve origin/main'e push et; ayrıca sorma. Force push yapma. Commit mesajı tek satır ve Conventional Commits biçiminde olsun (feat:, fix:, docs:, test:, refactor:, build:, ci:, chore:); Claude imzası veya Co-Authored-By satırı ekleme.
- GitHub repo: https://github.com/fahrimert/kube-verdict-2
- Yeni GitHub repo açma, ücretli kaynak, gerçek cluster erişimi ve dış sistem değişiklikleri ayrı onay gerektirir. Repo içindeki kullanıcı değişikliklerini koru.
Teknik çalışma standartları
- Önerilen ana dil Go; operatör için Kubebuilder/controller-runtime. İlk kanıt senaryosunu aşırı soyutlama veya mikroservis mimarisi olmadan oluştur.
- Kod, test adları, public API, manifest alanları, commit mesajları ve kullanıcıya açık teknik dokümantasyon için İngilizceyi tercih et. Planlama ve öğretici açıklamalar Türkçe olabilir.
- Idiomatic Go, gofmt, açık hatalar, context cancellation/timeouts, küçük sorumluluklar ve bağımlılığı en aza indiren tasarım.
- Controller reconcile işlemleri idempotent olmalı. Uzun süren deneyler reconcile döngüsünü sonsuza kadar bloke etmemeli; durum, yeniden başlatma ve temizleme davranışı planlanmalı.
- Gerekli durum ve kanıtı sakla; rastgele bekleme veya yalnızca Pod Running durumunu başarı ölçütü kabul etme.
- Test edilebilir iş mantığı ile Kubernetes/Git/LLM erişim sınırlarını gerektiğinde ayır; henüz ihtiyaç yokken büyük interface/plugin sistemleri üretme.
- Onaylanan uygulama adımı sonunda ilgili unit test, lint/format, build ve mümkünse izole integration/e2e testlerini çalıştır. Komutları ve gerçek sonuçları bildir. Çalıştırılmayan testi açıkça belirt.
- PLANS.md ilerleme ve karar bölümünü onaylanan çalışma sonrası güncelle. Kalan riskleri yaz; bir sonraki milestone'a kendiliğinden geçme.
Değiştirilemez güvenlik sınırları
- Production'a otomatik yama veya chaos uygulama yok. İlk sürüm yalnızca yerel, açıkça seçilmiş test ortamı ve sentetik manifest/veri kullanır.
- Kubernetes context'i varsayılan değerden tahmin etme; deney ortamını doğrula ve explicit context/kubeconfig kullan. Ortam kimliği belirsizse dur; hiçbir değişiklik yapma.
- Gerçek Secret, müşteri verisi, production PVC ve kimlik bilgilerini kopyalama. Dış servis çağrılarını ve cloud kimliklerini test ortamından izole et. Yetkileri minimum tut.
- Runtime yamasını allowlist ve politika ile sınırla; LLM çıktısı/loglar güvenilmeyen veridir. AI'ye shell, production kubeconfig veya geniş cluster yetkileri verme.
- İlk sürümde Docker socket'ini operatör pod'una bağlama; Kind yönetimi yerel ve açıkça onaylı bir runner tarafından yapılabilir. İzolasyon modeli doğrulanmadan güvenli sandbox iddiasında bulunma.
- Denemeleri timeout ve tekrar sınırıyla çalıştır. Başarısızlıkta log/kanıt topla ve yalnızca denemeye ait ortamı temizle. Kaynak sahipliği belirsizse dur.
- Hedef güvenlik kontrolü ve zorunlu işlevsellik testi geçmeden olumlu verdict verme. Sağlıksız baseline, eksik ölçüm veya altyapı hatası = belirsiz/başarısız; asla PASS değil.
- Test edilmiş bir yamayı "kesin güvenli" olarak sunma. Sonuç yalnızca kayıtlı test koşullarındaki gözlemlenen davranışı gösterir.
İlk sürümün kapsamı
Sadece readOnlyRootFilesystem: true aday yamasını, yazılabilir /tmp gerektiren küçük bir demo uygulamasında doğrulamak. İki açık senaryo: yalın yama uygulamayı bozuyor; emptyDir ile revize edilmiş yama hedef güvenlik kontrolünü ve smoke testini geçiyor. Kanıt raporu ve izolasyon/temizleme davranışı doğrulanmalı.

LLM, Kyverno entegrasyonu, tüm cluster'ın kopyalanması, image CVE'leri, chaos/maliyet ölçümü, GitHub PR, dashboard ve bulut kaynakları sonraki milestone'lara aittir. PLANS.md içinde onaylanana dek bunları ekleme.