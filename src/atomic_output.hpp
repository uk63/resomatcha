#pragma once
#include <filesystem>
#include <string>
#include <stdexcept>
#include <vector>
#include <unistd.h>
#include <sys/stat.h>
#include <cerrno>
#include <system_error>
namespace resomatcha {
// Publish fully written bytes by a no-replace hard link on the same filesystem.
// Existing destinations (including aliases and dangling symlinks) remain untouched.
inline void write_new_file(const std::filesystem::path& dest,const std::string& bytes) {
 if(dest.filename().empty())throw std::runtime_error("invalid output filename");
 auto parent=dest.parent_path();if(parent.empty())parent=".";
 auto pattern=(parent/".resomatcha-ir-XXXXXX").string();std::vector<char> name(pattern.begin(),pattern.end());name.push_back(0);
 int fd=mkstemp(name.data());if(fd<0)throw std::system_error(errno,std::generic_category(),"temporary output");
 struct Temp {int fd;const char* name;~Temp(){if(fd>=0)close(fd);unlink(name);}} temp{fd,name.data()};
 size_t off=0;while(off<bytes.size()){auto n=write(fd,bytes.data()+off,bytes.size()-off);if(n<0&&errno==EINTR)continue;if(n<=0)throw std::runtime_error("write failed");off+=n;}
 if(fsync(fd))throw std::system_error(errno,std::generic_category(),"sync output");
 if(fchmod(fd,0600))throw std::system_error(errno,std::generic_category(),"chmod output");
 temp.fd=-1;if(close(fd))throw std::system_error(errno,std::generic_category(),"close output");
 if(link(name.data(),dest.c_str()))throw std::system_error(errno,std::generic_category(),"publish output (existing files never overwritten)");
}
}
