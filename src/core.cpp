#include "core.hpp"
#include "instrument.hpp"
#include <algorithm>
#include <cmath>
#include <complex>
#include <fstream>
#include <stdexcept>
#include <filesystem>
#include <limits>
#include <locale>
#include <charconv>
#include <sstream>
#include <string_view>
#include <sys/stat.h>
namespace resomatcha {
constexpr double eps=2.22e-16, pi=3.14159265358979323846;
namespace {
bool is_ascii_space(int c) noexcept {
 return c==' '||c=='\t'||c=='\r'||c=='\n'||c=='\v'||c=='\f';
}
std::uint64_t check_regular_file_size(const std::string& path,std::uint64_t maxBytes,const char* errMsg) {
 struct stat s{};
 if(stat(path.c_str(),&s)!=0||!S_ISREG(s.st_mode)||s.st_size<=0||std::uint64_t(s.st_size)>maxBytes)
  throw std::runtime_error(errMsg);
 return std::uint64_t(s.st_size);
}
bool read_token(std::istream& in,std::string& out) {
 out.clear();
 std::streambuf* sb=in.rdbuf();
 if(!sb)throw std::runtime_error("profile read error");
 constexpr int eof=std::char_traits<char>::eof();
 int c=eof;
 for(;;){
  c=sb->sbumpc();
  if(c==eof){
   if(in.bad())throw std::runtime_error("profile read error");
   return false;
  }
  if(c<=0||c>=0x80)throw std::runtime_error("non-ASCII profile data");
  if(!is_ascii_space(c)){
   out.push_back(char(c));
   break;
  }
 }
 for(;;){
  c=sb->sgetc();
  if(c==eof)break;
  if(c<=0||c>=0x80)throw std::runtime_error("non-ASCII profile data");
  if(is_ascii_space(c))break;
  if(out.size()>=kMaxTokenBytes)throw std::runtime_error("oversized token");
  out.push_back(char(c));
  sb->sbumpc();
 }
 if(in.bad())throw std::runtime_error("profile read error");
 return true;
}
bool read_line_bounded(std::istream& in,std::string& out,size_t maxLen) {
 out.clear();
 std::streambuf* sb=in.rdbuf();
 if(!sb)throw std::runtime_error("invalid metadata header");
 constexpr int eof=std::char_traits<char>::eof();
 int c=eof;
 while((c=sb->sbumpc())!=eof) {
  if(c=='\n'){
   if(!out.empty()&&out.back()=='\r')out.pop_back();
   if(out.size()>maxLen)throw std::runtime_error("invalid metadata header");
   return true;
  }
  if(c<=0||c>=0x80)throw std::runtime_error("invalid metadata header");
  if(out.size()>maxLen)throw std::runtime_error("invalid metadata header");
  out.push_back(char(c));
 }
 if(in.bad())throw std::runtime_error("invalid metadata header");
 return false;
}
bool is_strict_decimal(std::string_view s) noexcept {
 size_t i=0,n=s.size();
 if(i<n&&(s[i]=='+'||s[i]=='-'))++i;
 bool hasInt=false,hasFrac=false;
 while(i<n&&s[i]>='0'&&s[i]<='9'){hasInt=true;++i;}
 if(i<n&&s[i]=='.'){++i;while(i<n&&s[i]>='0'&&s[i]<='9'){hasFrac=true;++i;}}
 if(!hasInt&&!hasFrac)return false;
 if(i<n&&(s[i]=='e'||s[i]=='E')){
  ++i;
  if(i<n&&(s[i]=='+'||s[i]=='-'))++i;
  bool hasExp=false;
  while(i<n&&s[i]>='0'&&s[i]<='9'){hasExp=true;++i;}
  if(!hasExp)return false;
 }
 return i==n;
}
double decimal(std::string_view token){
 if(!is_strict_decimal(token))throw std::runtime_error("bad numeric token");
 double x=0;const char* begin=token.data();const char* end=begin+token.size();
 if(*begin=='+')++begin;
 auto r=std::from_chars(begin,end,x,std::chars_format::general);
 if(r.ec!=std::errc{}||r.ptr!=end||!std::isfinite(x))throw std::runtime_error("bad numeric token");
 return x;
}
unsigned parse_uint(std::string_view token){
 if(token.empty())throw std::runtime_error("bad integer token");
 for(char ch:token)if(ch<'0'||ch>'9')throw std::runtime_error("bad integer token");
 unsigned v=0;
 auto r=std::from_chars(token.data(),token.data()+token.size(),v,10);
 if(r.ec!=std::errc{}||r.ptr!=token.data()+token.size())throw std::runtime_error("bad integer token");
 return v;
}
void validate_slot(const Profile& p){
 if(p.positioned||p.start!=83||p.step!=1||!p.observations||p.mag.size()<1000-82||p.mag.size()>23918||!std::isfinite(p.volume)||p.volume<=0||p.volume>1e6||std::none_of(p.mag.begin(),p.mag.end(),[](double x){return x>0;}))throw std::runtime_error("invalid guided slot");
 for(double x:p.mag)if(!std::isfinite(x)||x<0||x>1e12)throw std::runtime_error("invalid guided magnitude");
 validate_statistics(p);
}
}
void validate_metadata(const CaptureMetadata& m){
 if(!m.method){if(m!=CaptureMetadata{})throw std::runtime_error("invalid unknown metadata");return;}
 if(m.method>2||m.instrument>=instruments.size()||m.pickup>5||!std::isfinite(m.rate)||m.rate<44100||m.rate>48000||!std::isfinite(m.noise)||(m.noise!=0&&(m.noise<18||m.noise>36))||(m.method==2&&(m.instrument||m.noise||m.rate!=48000)))throw std::runtime_error("invalid capture metadata");
}
std::string profile_tag(std::istream& in,CaptureMetadata& m){
 std::string tag;if(!read_token(in,tag))throw std::runtime_error("empty profile");m={};if(tag!="GTM1")return tag;
 std::string line,tok;
 if(!read_line_bounded(in,line,kMaxMetadataLineBytes-4)||line.empty()||(line[0]!=' '&&line[0]!='\t'))throw std::runtime_error("invalid metadata header");
 std::istringstream header(line);header.imbue(std::locale::classic());
 std::string tMethod,tInst,tPickup,tRate,tNoise,extra;
 if(!read_token(header,tMethod)||!read_token(header,tInst)||!read_token(header,tPickup)||!read_token(header,tRate)||!read_token(header,tNoise)||read_token(header,extra))
  throw std::runtime_error("invalid metadata header");
 m.method=parse_uint(tMethod);m.instrument=parse_uint(tInst);m.pickup=parse_uint(tPickup);m.rate=decimal(tRate);m.noise=decimal(tNoise);
 if(!m.method)throw std::runtime_error("invalid metadata header");
 validate_metadata(m);
 if(!read_token(in,tag)||(tag!="GTP1"&&tag!="GTP2"&&tag!="GTP3"&&tag!="GTP4"))throw std::runtime_error("metadata requires native profile");
 return tag;
}
void require_merge_metadata(const CaptureMetadata&a,const CaptureMetadata&b){if(a!=b)throw std::runtime_error("capture metadata differs or is unknown; use matching settings or start a new profile");}
namespace {
GuidedProfiles load_guided_stream(std::istream& in,std::uint64_t fileSize,const std::string& tag,const CaptureMetadata& m){
 if(m.method&&(m.method!=1||m.instrument))throw std::runtime_error("invalid positional metadata");
 std::string countTok;
 if(!read_token(in,countTok)||(tag!="GTP3"&&tag!="GTP4")||parse_uint(countTok)!=36)throw std::runtime_error("positional profile required");
 const bool rich=tag=="GTP4";if(!rich&&fileSize>kMaxGTP3Bytes)throw std::runtime_error("oversized GTP3");
 GuidedProfiles slots;
 std::string recTag,idxTok,midiTok,volTok,binsTok,obsTok,hitsTok,m2Tok;
 for(unsigned i=0;i<36;++i){
  auto& p=slots[i];
  if(!read_token(in,recTag)||!read_token(in,idxTok)||!read_token(in,midiTok)||!read_token(in,volTok)||!read_token(in,binsTok))
   throw std::runtime_error("invalid guided record");
  unsigned index=parse_uint(idxTok), midi=parse_uint(midiTok), bins=parse_uint(binsTok);
  if(recTag!="NOTE"||index!=i+1||int(midi)!=guided_midi(i)||bins<1000-82||bins>23918)throw std::runtime_error("invalid guided record");
  p.volume=decimal(volTok);p.mag.resize(bins);p.observations=1;
  if(rich){
   if(!read_token(in,obsTok))throw std::runtime_error("invalid slot observations");
   p.observations=parse_uint(obsTok);
   if(p.observations<1||p.observations>1000000)throw std::runtime_error("invalid slot observations");
  }
  p.hits.assign(bins,1);p.m2.assign(bins,0);
  for(unsigned k=0;k<bins;++k){
   if(!read_token(in,recTag))throw std::runtime_error("truncated guided spectrum");
   p.mag[k]=decimal(recTag);
   if(rich){
    if(!read_token(in,hitsTok)||!read_token(in,m2Tok))throw std::runtime_error("truncated slot statistics");
    p.hits[k]=parse_uint(hitsTok);
    p.m2[k]=decimal(m2Tok);
   }
  }
  validate_slot(p);
 }
 if(read_token(in,recTag))throw std::runtime_error("unexpected guided data");
 return slots;
}
}
GuidedProfiles load_guided(const std::string& path,CaptureMetadata* metadata){
 const auto fileSize=check_regular_file_size(path,kMaxProfileBytes,"invalid guided file");
 char ioBuf[65536];
 std::ifstream in;in.rdbuf()->pubsetbuf(ioBuf,sizeof(ioBuf));in.open(path);
 if(!in)throw std::runtime_error("invalid guided file");in.imbue(std::locale::classic());
 CaptureMetadata m;std::string tag=profile_tag(in,m);if(metadata)*metadata=m;
 return load_guided_stream(in,fileSize,tag,m);
}
Profile aggregate_guided(const GuidedProfiles& slots){Profile p{};for(const auto& slot:slots){validate_slot(slot);accumulate(p,slot);}p.positioned=true;return p;}
Profile aggregate_balanced(const GuidedProfiles& slots){
 Profile result{};
 for(const auto& slot:slots){validate_slot(slot);Profile mean{};mean.volume=slot.volume;mean.mag=slot.mag;mean.observations=1;mean.hits=slot.hits;for(auto& h:mean.hits)h=h?1:0;mean.m2.assign(mean.mag.size(),0);accumulate(result,mean);}
 result.positioned=true;return result;
}
QualityReport diagnose_guided(const GuidedProfiles& slots){
 QualityReport result;double worst=-1;unsigned least=1000001;unsigned leastIndex=0;
 for(unsigned i=0;i<36;++i){const auto& p=slots[i];validate_slot(p);auto& q=result.positions[i];q.observations=p.observations;
  constexpr size_t lo=100-83;const size_t hi=std::min<size_t>(8000-83,p.mag.size()-1);double peak=*std::max_element(p.mag.begin()+lo,p.mag.begin()+hi+1);unsigned eligible=0,repeated=0,measured=0;for(size_t k=lo;k<=hi;++k)measured+=p.hits[k]>0;q.measuredCoverage=double(measured)/(8000-100+1);double variance=0,power=0;
  if(peak>0)for(size_t k=lo;k<=hi;++k){if(!p.hits[k]||p.mag[k]<peak*.01)continue;++eligible;if(p.hits[k]<2)continue;++repeated;variance+=p.m2[k]/(p.hits[k]-1);power+=p.mag[k]*p.mag[k];}
  if(eligible)q.repeatCoverage=double(repeated)/eligible;if(power>0)q.relativeSpread=std::sqrt(variance/power);
  if(q.repeatCoverage>=.5&&q.relativeSpread>=.25&&q.relativeSpread>worst){worst=q.relativeSpread;result.recommended=i+1;}
  if((q.observations<2||q.repeatCoverage<.5)&&q.observations<least){least=q.observations;leastIndex=i+1;}
 }
 if(!result.recommended)result.recommended=leastIndex;return result;
}
Profile load(const std::string& path){
 const auto fileSize=check_regular_file_size(path,kMaxProfileBytes,"invalid profile file");
 char ioBuf[65536];
 std::ifstream in;in.rdbuf()->pubsetbuf(ioBuf,sizeof(ioBuf));in.open(path);
 if(!in)throw std::runtime_error("invalid profile file");in.imbue(std::locale::classic());
 Profile p{}; std::string first=profile_tag(in,p.metadata);
 if(first=="GTP3"||first=="GTP4"){auto a=aggregate_guided(load_guided_stream(in,fileSize,first,p.metadata));a.metadata=p.metadata;return a;}
 if(fileSize>kMaxLegacyBytes)throw std::runtime_error("oversized legacy profile");
 const bool rich=first=="GTP2", native=rich||first=="GTP1";
 if(native) {
  std::string startTok,stepTok,volTok;
  if(!read_token(in,startTok)||!read_token(in,stepTok)||!read_token(in,volTok))throw std::runtime_error("bad header");
  p.start=decimal(startTok);p.step=decimal(stepTok);p.volume=decimal(volTok);
 }
 if(rich) {
  std::string obsTok;
  if(!read_token(in,obsTok))throw std::runtime_error("bad observation count");
  p.observations=parse_uint(obsTok);
  if(p.observations<1||p.observations>1000000)throw std::runtime_error("bad observation count");
 }
 else if(!native) {p.volume=decimal(first);}
 std::string token,countTok,m2Tok;
 while(read_token(in,token)){
  double x=decimal(token);
  if(!std::isfinite(x)||x<0||x>1e12||p.mag.size()>=24000)throw std::runtime_error("bad magnitude");
  p.mag.push_back(x);
  if(rich){
   if(!read_token(in,countTok)||!read_token(in,m2Tok))throw std::runtime_error("incomplete statistics");
   unsigned count=parse_uint(countTok);
   double m2=decimal(m2Tok);
   p.hits.push_back(count);p.m2.push_back(m2);
  }
 }
 if(!native){if(p.mag.size()==23957||p.mag.size()==23959)p.start=42;else if(p.mag.size()!=23916&&p.mag.size()!=23918)throw std::runtime_error("unsupported XT plaintext profile length");}
 if(std::none_of(p.mag.begin(),p.mag.end(),[](double v){return v>0;}))throw std::runtime_error("empty spectrum");
 if(!std::isfinite(p.volume)||p.volume<=0||p.volume>1e6||!std::isfinite(p.start)||!std::isfinite(p.step)||p.start<0||p.start>1000||p.step<=0||p.step>100||p.mag.size()<4||p.start+p.step*(p.mag.size()-1)>24001)throw std::runtime_error("bad profile dimensions"); validate_statistics(p);if(p.metadata.method&&(p.start!=instruments[p.metadata.instrument].start||p.step!=1||(p.metadata.method==1)!=bool(p.observations)))throw std::runtime_error("metadata/profile mismatch");return p;
}
void validate_statistics(const Profile& p){
 if(!p.observations){if(!p.hits.empty()||!p.m2.empty())throw std::runtime_error("unexpected statistics");return;}
 if(p.observations>1000000||p.hits.size()!=p.mag.size()||p.m2.size()!=p.mag.size())throw std::runtime_error("bad statistics dimensions");
 for(size_t i=0;i<p.mag.size();++i)if(p.hits[i]>p.observations||(!p.hits[i]&&p.mag[i]!=0)||!std::isfinite(p.m2[i])||p.m2[i]<0||p.m2[i]>1e30||(p.hits[i]<=1&&p.m2[i]!=0))throw std::runtime_error("bad statistics values");
}
void accumulate(Profile& a,const Profile& b){
 validate_statistics(a);validate_statistics(b);if(a.positioned||b.positioned)throw std::runtime_error("positional profiles require per-position merge");if(!b.observations)throw std::runtime_error("missing observation statistics");
 if(!a.observations&&a.mag.empty()){a=b;return;}
 if(!a.observations||a.start!=b.start||a.step!=b.step||a.observations>1000000-b.observations)throw std::runtime_error("incompatible statistics");
 unsigned total=a.observations+b.observations;a.volume+=(b.volume-a.volume)*b.observations/total;
 size_t old=a.mag.size();if(b.mag.size()>old){a.mag.resize(b.mag.size());a.hits.resize(b.mag.size());a.m2.resize(b.mag.size());}
 for(size_t i=0;i<b.mag.size();++i){if(!b.hits[i])continue;double delta=b.mag[i]-a.mag[i];unsigned n=a.hits[i],m=b.hits[i],t=n+m;a.mag[i]+=delta*m/t;a.m2[i]+=b.m2[i]+delta*delta*(double(n)*m/t);a.hits[i]=t;}
 a.observations=total;validate_statistics(a);
}
bool has_missing(const Profile& p){return p.observations&&std::find(p.hits.begin(),p.hits.end(),0u)!=p.hits.end();}
// Conservative support at interpolation endpoints; a gap is not a physical zero.
static double support(const Profile& p,double f){if(!p.observations)return 1.;double x=(f-p.start)/p.step;if(x<0||x>p.mag.size()-1)return 0.;size_t i=size_t(x),j=std::min(i+1,p.mag.size()-1);return p.hits[i]&&(x==double(i)||p.hits[j])?1.:0.;}
// Relative standard error and coverage, heuristic (not calibrated probability).
double confidence(const Profile& p,double f){if(!p.observations)return 1.;double x=(f-p.start)/p.step;if(x<0)x=0;if(x>p.mag.size()-1)return 0.;auto at=[&](size_t i){double n=p.hits[i];double rel=n>1?std::sqrt(p.m2[i]/(n*(n-1)))/std::max(1e-12,p.mag[i]):1.;return (n/p.observations)*std::min(1.,n/4.)/(1.+rel*rel);};size_t i=size_t(x);return i+1<p.mag.size()?at(i)+(at(i+1)-at(i))*(x-i):at(i);}
static Vec grid(size_t n,double start,double end){Vec x(n);for(size_t i=0;i<n;i++)x[i]=start+(end-start)*i/(n-1);return x;}
// Not-a-knot cubic spline, second derivatives, eliminate endpoint equations.
Vec spline(const Vec& x,const Vec& y,const Vec& q,bool positive){
 size_t n=x.size(); if(n<4||y.size()!=n)throw std::runtime_error("spline dimensions");Vec h(n-1),a(n-2),b(n-2),c(n-2),d(n-2),m(n);
 for(size_t i=0;i<n-1;i++)h[i]=x[i+1]-x[i];
 for(size_t i=1;i<n-1;i++){size_t j=i-1; a[j]=h[i-1];b[j]=2*(h[i-1]+h[i]);c[j]=h[i];d[j]=6*((y[i+1]-y[i])/h[i]-(y[i]-y[i-1])/h[i-1]);}
 b[0]+=a[0]*(h[0]+h[1])/h[1];c[0]-=a[0]*h[0]/h[1];a[0]=0;
 size_t j=n-3;b[j]+=c[j]*(h[n-3]+h[n-2])/h[n-3];a[j]-=c[j]*h[n-2]/h[n-3];c[j]=0;
 for(size_t i=1;i<n-2;i++){double k=a[i]/b[i-1];b[i]-=k*c[i-1];d[i]-=k*d[i-1];}
 m[n-2]=d[n-3]/b[n-3];for(size_t i=n-3;i>0;i--)m[i]=(d[i-1]-c[i-1]*m[i+1])/b[i-1];
 m[0]=((h[0]+h[1])*m[1]-h[0]*m[2])/h[1];m[n-1]=((h[n-3]+h[n-2])*m[n-2]-h[n-2]*m[n-3])/h[n-3];
 Vec out;out.reserve(q.size()); for(double f:q){auto it=std::upper_bound(x.begin(),x.end(),f);size_t i=it==x.begin()?0:std::min(n-2,size_t(it-x.begin()-1)); double A=(x[i+1]-f)/h[i],B=1-A;double v=A*y[i]+B*y[i+1]+((A*A*A-A)*m[i]+(B*B*B-B)*m[i+1])*h[i]*h[i]/6;out.push_back(positive?std::max(eps,v):v);}return out;
}
using C=std::complex<double>;using CV=std::vector<C>;
void fft(CV& a,bool inv){size_t n=a.size();for(size_t i=1,j=0;i<n;i++){size_t b=n>>1;for(;j&b;b>>=1)j^=b;j^=b;if(i<j)std::swap(a[i],a[j]);}for(size_t l=2;l<=n;l*=2){C w0=std::polar(1.,(inv?2:-2)*pi/l);for(size_t i=0;i<n;i+=l){C w=1;for(size_t j=0;j<l/2;j++){C u=a[i+j],v=a[i+j+l/2]*w;a[i+j]=u+v;a[i+j+l/2]=u-v;w*=w0;}}}if(inv)for(auto&v:a)v/=n;}
static Vec minphase(const Vec& m,bool ref){size_t n=ref?2*m.size():2*(m.size()-1);CV c(n);for(size_t i=0;i<n;i++){size_t k=i<m.size()?i:(ref?n-1-i:n-i);c[i]=std::log(std::max(eps,m[k]));}fft(c,true);for(size_t i=1;i<n/2;i++)c[i]*=2.;for(size_t i=n/2+1;i<n;i++)c[i]=0;fft(c,false);for(auto&v:c)v=std::exp(v);fft(c,true);Vec h(n);for(size_t i=0;i<n;i++)h[i]=c[i].real();return h;}
static double linear(const Vec&v,double x){if(x<=0)return v.front();if(x>=v.size()-1)return v.back();size_t i=x;return v[i]+(v[i+1]-v[i])*(x-i);}
static double high_taper(double low,double high){return std::min(2000.,std::max(1.,(high-low)*.25));}
static double db(double a){return 20*std::log10(std::max(1e-12,a));}
// Bilateral, locally regularized log-ratio. All work is off the audio thread.
static Vec regularized_magnitude(const Profile& s,const Profile& t,const Vec& x,double limit,bool reliable,double floorDb){
 const size_t n=x.size();const double df=x[1]-x[0];
 const double low=std::max(s.start,t.start), high=std::min({x.back(),s.start+s.step*(s.mag.size()-1),t.start+t.step*(t.mag.size()-1)});
 if(high<=low)throw std::runtime_error("no shared frequency band");
 const size_t first=std::lower_bound(x.begin(),x.end(),low)-x.begin(), last=std::upper_bound(x.begin(),x.end(),high)-x.begin();
 if(last<=first+1)throw std::runtime_error("shared frequency band too narrow");
 Vec a(n),b(n),pa(n+1),pb(n+1),c(n),r(n),m(n,1.);double peakA=0,peakB=0;
 for(size_t i=first;i<last;++i){a[i]=linear(s.mag,(x[i]-s.start)/s.step);b[i]=linear(t.mag,(x[i]-t.start)/t.step);peakA=std::max(peakA,a[i]);peakB=std::max(peakB,b[i]);}
 if(peakA==0||peakB==0)return m;
 for(size_t i=0;i<n;++i){double u=a[i]/peakA,v=b[i]/peakB;pa[i+1]=pa[i]+u*u;pb[i+1]=pb[i]+v*v;}
 const double floor=std::pow(10.,floorDb/20.);
 auto radius=[&](double f,double octave){return std::max<size_t>(2,size_t(std::ceil(f*(std::pow(2.,octave)-1)/df)));};
 auto gate=[](double value,double threshold){double z=value/threshold;return z*z/(1+z*z);};
 for(size_t i=first;i<last;++i){size_t w=radius(x[i],1./6),l=std::max(first,i>w?i-w:0),h=std::min(last,i+w+1);double fa=std::max(floor,.1*std::sqrt(std::max(0.,pa[h]-pa[l])/(h-l))),fb=std::max(floor,.1*std::sqrt(std::max(0.,pb[h]-pb[l])/(h-l)));
  r[i]=std::clamp(20*(std::log10(peakB)-std::log10(peakA)+std::log10(std::max(b[i]/peakB,1e-15))-std::log10(std::max(a[i]/peakA,1e-15))),-limit,limit);
  // Broad attenuation may be the desired tone; retain local notch guard.
  if(r[i]<0){fa=std::max(1e-15,.1*std::sqrt(std::max(0.,pa[h]-pa[l])/(h-l)));fb=std::max(1e-15,.1*std::sqrt(std::max(0.,pb[h]-pb[l])/(h-l)));}
  c[i]=std::min(gate(a[i]/peakA,fa),gate(b[i]/peakB,fb))*std::min(support(s,x[i]),support(t,x[i]));if(reliable)c[i]*=std::min(confidence(s,x[i]),confidence(t,x[i]));
 }
 auto smoothstep=[](double v){v=std::clamp(v,0.,1.);return v*v*(3-2*v);};
 for(size_t i=first;i<last;++i){size_t w=radius(x[i],1./12),l=std::max(first,i>w?i-w:0),h=std::min(last,i+w+1);double sum=0,weight=0;for(size_t j=l;j<h;++j){double k=(1.-double(i>j?i-j:j-i)/(w+1))*c[j];sum+=k*r[j];weight+=k;}
  double edge=smoothstep((x[i]-low)/(low<83?5.:std::max(30.,low*(std::pow(2.,1./3)-1))))*smoothstep((high-x[i])/high_taper(low,high));
  double d=weight>0?c[i]*edge*sum/weight:0.;m[i]=std::pow(10.,std::clamp(d,-limit,limit)/20.);
 }return m;
}
IR generate(const Profile&s,const Profile&t,double rate,bool ref,double limit,bool gain,double morph,bool reliable,bool regularized,double floorDb){
 if(!std::isfinite(rate)||rate<44100||rate>48000)throw std::runtime_error("Sample rate must be between 44100 and 48000 Hz inclusive");if(!std::isfinite(limit)||limit<3||limit>24)throw std::runtime_error("bad limit");
 if(gain&&s.metadata.method!=t.metadata.method)throw std::runtime_error("Profile Gain requires matching capture methods (or two legacy profiles)");
 if(!std::isfinite(morph)||morph<0||morph>1)throw std::runtime_error("bad morph");
 if(!ref&&regularized&&(!std::isfinite(floorDb)||floorDb< -60||floorDb> -20))throw std::runtime_error("bad regularization floor");
 Vec x=grid(4096,0,24000),m;int junction=-1;double g=gain?t.volume/s.volume:1.;
 if(ref){
  if(has_missing(s)||has_missing(t))throw std::runtime_error("Reference cannot use missing frequency bins; use Enhanced");
  const bool bass=s.start==42&&t.start==42;const size_t count=bass?23958:23917;
  if(rate!=48000||s.step!=1||t.step!=1||(!bass&&(s.start!=83||t.start!=83)))throw std::runtime_error("Reference requires 48kHz and matching XT guitar (83Hz) or bass (42Hz) axes");
  if(s.mag.size()<count-1||s.mag.size()>count+1||t.mag.size()<count-1||t.mag.size()>count+1)throw std::runtime_error("Reference requires full XT-length spectra; use Enhanced for short-band captures");
  size_t n=std::min({s.mag.size(),t.mag.size(),count});Vec f=grid(n,s.start,s.start+n-1),r(n);for(size_t i=0;i<n;i++)r[i]=t.mag[i]/(s.mag[i]==0?eps:s.mag[i]);m=spline(f,r,x,true);std::fill_n(m.begin(),bass?8:15,r.front());size_t k=std::upper_bound(x.begin(),x.end(),bass?10000:20000)-x.begin();for(;k<m.size();k++)m[k]=m[k-1]*(bass?.99:.995);auto smooth=[&](size_t n){auto q=grid(n,0,24000);return spline(q,spline(x,m,q,true),x,true);};auto lo=smooth(1024),hi=smooth(bass?128:512);for(int i=bass?683:171;i>0;i--)if(std::abs(lo[i]-hi[i])<.01){junction=i;break;}if(junction<0)throw std::runtime_error("no junction");m=hi;std::copy_n(lo.begin(),junction,m.begin());
 }else if(regularized){
  x=grid(4097,0,rate/2);m=regularized_magnitude(s,t,x,limit,reliable,floorDb);g=std::clamp(g,std::pow(10.,-limit/20),std::pow(10.,limit/20));
 }else{
  size_t n=4097;x=grid(n,0,rate/2);Vec r(n);const bool sparse=has_missing(s)||has_missing(t), extendedLow=s.start<83||t.start<83;const double low=std::max(s.start,t.start),end=std::min(s.start+s.step*(s.mag.size()-1),t.start+t.step*(t.mag.size()-1));if(end<=low)throw std::runtime_error("no shared frequency band");const bool strictLow=low>83;const double lowerWidth=std::min(std::max(30.,low/3.),(end-low)*.25);auto lowerGate=[&](double f){double a=std::clamp((f-low)/lowerWidth,0.,1.);return a*a*(3-2*a);};double floor=*std::max_element(s.mag.begin(),s.mag.end())*1e-4;floor=std::max(floor,eps);for(size_t i=0;i<n;i++){double f=x[i],a=linear(s.mag,(f-s.start)/s.step),b=linear(t.mag,(f-t.start)/t.step);double conf=a*a/(a*a+floor*floor);double v=conf*(db(b)-db(a));if(reliable)v*=std::min(confidence(s,f),confidence(t,f));double fade=std::clamp((end-f)/high_taper(low,end),0.,1.);r[i]=std::clamp(v,-limit,limit)*fade;if((extendedLow||strictLow)&&f<low)r[i]=0;if(sparse)r[i]*=std::min(support(s,f),support(t,f));}
  auto smooth=[&](size_t k){auto q=grid(k,0,rate/2);return spline(q,spline(x,r,q,false),x,false);};auto lo=smooth(1024),hi=smooth(512);m.resize(n);for(size_t i=0;i<n;i++){double w=std::clamp((x[i]-700)/600,0.,1.);w=w*w*(3-2*w);double d=std::clamp((1-w)*lo[i]+w*hi[i],-limit,limit);if(extendedLow){double a=std::clamp((x[i]-100)/100.,0.,1.);d=(1-a)*r[i]+a*d;if(x[i]<low)d=0;else d*=std::clamp((x[i]-low)/5.,0.,1.);}if(strictLow)d*=lowerGate(x[i]);if(sparse)d*=std::min(support(s,x[i]),support(t,x[i]));m[i]=std::pow(10.,d/20.);}g=std::clamp(g,std::pow(10.,-limit/20),std::pow(10.,limit/20));
 }
 if(morph==0)return IR{{1.f},junction,0};
 if(morph!=1){for(auto& v:m)v=std::pow(std::max(eps,v),morph);g=std::pow(g,morph);}
 Vec h=minphase(m,ref);for(auto&v:h){v*=g;if(!std::isfinite(v)||std::abs(v)>1e6)throw std::runtime_error("unsafe IR");}
 const bool fullBand=regularized||s.start!=83||t.start!=83||has_missing(s)||has_missing(t)||std::min(s.start+s.step*(s.mag.size()-1),t.start+t.step*(t.mag.size()-1))<10083;size_t len=h.size();double err=0;if(!ref){CV full(32768);for(size_t i=0;i<h.size();i++)full[i]=h[i];fft(full,false);for(size_t n:{512u,1024u,2048u,4096u}){CV shortH(32768);for(size_t i=0;i<n;i++)shortH[i]=h[i];fft(shortH,false);double mx=0,ss=0;size_t count=0;for(size_t i=0;i<16385;i++){double f=i*rate/32768;if(!fullBand&&(f<83||f>10000))continue;double e=db(std::abs(shortH[i]))-db(std::abs(full[i]));mx=std::max(mx,std::abs(e));ss+=e*e;count++;}if(mx<=.5&&std::sqrt(ss/count)<=.1){len=n;err=mx;break;}}}
 IR out;out.junction=junction;out.error=err;out.h.assign(h.begin(),h.begin()+len);return out;
}
double apply_gain_safety(IR& ir,GainSafety policy){
 double l1=0;for(float x:ir.h){if(!std::isfinite(x))throw std::runtime_error("nonfinite IR");l1+=std::abs(double(x));}
 if(ir.h.empty())throw std::runtime_error("empty IR");
 if(policy==GainSafety::Raw||l1<=32.)return 0.;
 if(policy==GainSafety::Reject)throw std::runtime_error("unsafe IR gain (L1 > 32)");
 double scale=31.99/l1;for(float& x:ir.h)x=float(x*scale);return 20*std::log10(scale);
}

}
