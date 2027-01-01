#pragma once
#include "core.hpp"
#include <array>
#include <cstdint>
#include <stdexcept>
#include <memory>
#include <openssl/evp.h>
#include <sys/stat.h>
#include <fcntl.h>
#include <unistd.h>
#include <cerrno>
// Only the prepared-cache test provides timers.
#ifndef RESOMATCHA_WORKER_SCOPE
#define RESOMATCHA_WORKER_SCOPE(stage)
#endif
namespace resomatcha {
using ProfileDigest=std::array<char,65>;
inline bool valid_digest(const ProfileDigest& d) noexcept {
 if(d[64])return false;
 for(unsigned i=0;i<64;++i)if(!((d[i]>='0'&&d[i]<='9')||(d[i]>='a'&&d[i]<='f')))return false;
 return true;
}
// Non-RT only. Bound I/O and reject nonregular paths before reading.
inline ProfileDigest profile_digest(const char* path) {
 RESOMATCHA_WORKER_SCOPE(hash);
 struct Fd {int v; ~Fd(){if(v>=0)close(v);}} fd{open(path,O_RDONLY|O_CLOEXEC|O_NONBLOCK)};
 struct stat a{},b{};
 if(fd.v<0||fstat(fd.v,&a)||!S_ISREG(a.st_mode)||a.st_size<0||std::uint64_t(a.st_size)>kMaxProfileBytes)throw std::runtime_error("invalid digest file");
 std::unique_ptr<EVP_MD_CTX,decltype(&EVP_MD_CTX_free)> ctx(EVP_MD_CTX_new(),EVP_MD_CTX_free);
 if(!ctx||EVP_DigestInit_ex(ctx.get(),EVP_sha256(),nullptr)!=1)throw std::runtime_error("SHA256 init failed");
 std::array<unsigned char,16384> buf;std::uint64_t total=0;
 for(;;){ssize_t n;{RESOMATCHA_WORKER_SCOPE(read);n=read(fd.v,buf.data(),buf.size());}if(n<0&&errno==EINTR)continue;if(n<0)throw std::runtime_error("digest read failed");if(!n)break;total+=n;if(total>kMaxProfileBytes||EVP_DigestUpdate(ctx.get(),buf.data(),n)!=1)throw std::runtime_error("digest update failed");}
 if(fstat(fd.v,&b)||total!=std::uint64_t(a.st_size)||a.st_size!=b.st_size||a.st_mtim.tv_sec!=b.st_mtim.tv_sec||a.st_mtim.tv_nsec!=b.st_mtim.tv_nsec||a.st_ctim.tv_sec!=b.st_ctim.tv_sec||a.st_ctim.tv_nsec!=b.st_ctim.tv_nsec)throw std::runtime_error("profile changed while hashing");
 unsigned char digest[32];unsigned n=0;if(EVP_DigestFinal_ex(ctx.get(),digest,&n)!=1||n!=32)throw std::runtime_error("digest final failed");
 constexpr char hex[]="0123456789abcdef";ProfileDigest out{};for(unsigned i=0;i<32;++i){out[2*i]=hex[digest[i]>>4];out[2*i+1]=hex[digest[i]&15];}return out;
}
}
