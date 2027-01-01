#include "wav_input.hpp"
#include <array>
#include <bit>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <stdexcept>
namespace resomatcha {
namespace {
uint32_t le(const unsigned char* p,unsigned n){uint32_t x=0;for(unsigned i=0;i<n;++i)x|=uint32_t(p[i])<<(8*i);return x;}
void check(bool ok,const char* message){if(!ok)throw std::runtime_error(message);}
void read(std::istream& in,unsigned char* p,size_t n){check(bool(in.read(reinterpret_cast<char*>(p),n)),"truncated WAV");}
}
WavInput read_capture_wav(const std::string& path,unsigned channel,unsigned maxSeconds){
 namespace fs=std::filesystem;check(fs::is_regular_file(path),"WAV must be a regular file");auto size=fs::file_size(path);check(size>=12&&size<=512ull*1024*1024,"WAV file size out of bounds");std::ifstream in(path,std::ios::binary);std::array<unsigned char,64> b{};read(in,b.data(),12);check(!memcmp(b.data(),"RIFF",4)&&!memcmp(b.data()+8,"WAVE",4),"expected little-endian RIFF/WAVE");uint64_t end=uint64_t(le(b.data()+4,4))+8;check(end==size,"RIFF size mismatch");
 unsigned format=0,channels=0,rate=0,bits=0,align=0;uint64_t offset=0,bytes=0;bool haveFmt=false,haveData=false;
 for(uint64_t pos=12;pos<end;){check(end-pos>=8,"truncated chunk header");in.seekg(pos);read(in,b.data(),8);uint32_t n=le(b.data()+4,4);uint64_t next=pos+8+uint64_t(n)+(n&1u);check(next<=end,"invalid chunk size");
  if(!memcmp(b.data(),"fmt ",4)){check(!haveFmt&&n>=16&&n<=64,"invalid fmt chunk");haveFmt=true;read(in,b.data(),n);format=le(b.data(),2);channels=le(b.data()+2,2);rate=le(b.data()+4,4);auto byteRate=le(b.data()+8,4);align=le(b.data()+12,2);bits=le(b.data()+14,2);
   if(format==0xfffe){constexpr unsigned char guidTail[]={0,0,0,0,0x10,0,0x80,0,0,0xaa,0,0x38,0x9b,0x71};check(n>=40&&le(b.data()+16,2)>=22&&le(b.data()+18,2)==bits&&!memcmp(b.data()+26,guidTail,14),"unsupported extensible WAV");format=le(b.data()+24,2);}
   check((format==1&&(bits==8||bits==16||bits==24||bits==32))||(format==3&&(bits==32||bits==64)),"unsupported WAV encoding");check(channels>=1&&channels<=16&&(rate==44100||rate==48000)&&align==channels*(bits/8)&&byteRate==rate*align,"unsupported WAV channels/rate/alignment");
  }else if(!memcmp(b.data(),"data",4)){check(!haveData,"duplicate data chunk");haveData=true;offset=pos+8;bytes=n;}pos=next;
 }
 check(haveFmt&&haveData&&bytes&&bytes%align==0,"missing or incomplete WAV frames");check(channel<=channels&&(channel||channels==1),"select --channel for multichannel WAV");if(!channel)channel=1;auto frames=bytes/align;check(frames>=uint64_t(rate)*2&&frames<=uint64_t(rate)*maxSeconds,"WAV duration out of range");WavInput result{rate,std::vector<float>(frames)};in.seekg(offset);std::array<unsigned char,128> frame{};unsigned width=bits/8;
 for(size_t i=0;i<frames;++i){read(in,frame.data(),align);auto p=frame.data()+(channel-1)*width;double x;
  if(format==3){if(bits==32)x=std::bit_cast<float>(le(p,4));else x=std::bit_cast<double>(uint64_t(le(p,4))|(uint64_t(le(p+4,4))<<32));}
  else if(bits==8)x=(int(p[0])-128)/128.;else {uint64_t v=le(p,width);int64_t signedValue=(v&(1ull<<(bits-1)))?int64_t(v)-int64_t(1ull<<bits):int64_t(v);x=std::ldexp(double(signedValue),1-int(bits));}
  check(std::isfinite(x)&&std::abs(x)<=1.,"nonfinite or out-of-range WAV sample");result.samples[i]=float(x);
 }return result;
}
}
