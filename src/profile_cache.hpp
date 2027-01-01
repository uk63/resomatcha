#pragma once
#include "core.hpp"
#include "profile_digest.hpp"
#include <sys/stat.h>
#include <locale>
#include <stdexcept>
#include <string>
#include <utility>
#include <fstream>
namespace resomatcha {
// Single-entry, worker-only cache. Never store per-position arrays here.
class ProfileCache {
    struct Stamp {
        dev_t dev; ino_t ino; off_t size; timespec mtime,ctime;
        bool operator==(const Stamp& b) const noexcept {
            return dev==b.dev && ino==b.ino && size==b.size &&
                mtime.tv_sec==b.mtime.tv_sec && mtime.tv_nsec==b.mtime.tv_nsec &&
                ctime.tv_sec==b.ctime.tv_sec && ctime.tv_nsec==b.ctime.tv_nsec;
        }
    };
    static Stamp stamp(const std::string& p) {
        struct stat s{};
        if(stat(p.c_str(),&s)||!S_ISREG(s.st_mode)||s.st_size<=0||std::uint64_t(s.st_size)>kMaxProfileBytes)
            throw std::runtime_error("invalid cached profile path");
        return {s.st_dev,s.st_ino,s.st_size,s.st_mtim,s.st_ctim};
    }
    void invalidate() noexcept {
        valid_=false;
        path_.clear();
        stamp_={};
        profile_={};
        balanced_={};
        quality_={};
        digest_={};
    }
    std::string path_; Stamp stamp_{}; Profile profile_{}, balanced_{}; QualityReport quality_{}; bool valid_=false;
    size_t loads_=0; ProfileDigest digest_{};
public:
    // An in-place rewrite can preserve size and both timestamps on coarse
    // filesystems. A pinned State request must match the current bytes even
    // on a prepared-bank hit. Any mismatch invalidates stale cached state so
    // subsequent unpinned requests cannot reuse obsolete content. Worker only.
    bool matches_pin(const std::string& path, const ProfileDigest& pin) {
        if (!pin[0]) return true;
        ProfileDigest actual{};
        try {
            actual = profile_digest(path.c_str());
        } catch (...) {
            if (valid_ && path_ == path) invalidate();
            throw;
        }
        if (actual != pin) {
            if (valid_ && path_ == path) invalidate();
            return false;
        }
        if (valid_ && path_ == path && digest_ != actual) invalidate();
        return true;
    }
    const Profile& get(const std::string& path, bool balanced=false, const ProfileDigest& pin={}) {
        Stamp before{};
        try {
            before=stamp(path);
        } catch (...) {
            if(valid_ && path_==path) invalidate();
            throw;
        }
        if(valid_ && path_==path && stamp_==before && (!pin[0] || pin==digest_)) {
            if(pin[0]) {
                ProfileDigest actual{};
                try {
                    actual=profile_digest(path.c_str());
                } catch (...) {
                    invalidate();
                    throw;
                }
                if(actual!=pin) {
                    invalidate();
                    throw std::runtime_error("cached profile changed");
                }
            }
            return balanced&&!balanced_.mag.empty()?balanced_:profile_;
        }
        invalidate();
        CaptureMetadata metadata;
        std::string tag;
        {
            std::ifstream in(path);
            if(!in)throw std::runtime_error("invalid cached profile path");
            in.imbue(std::locale::classic());
            tag=profile_tag(in,metadata);
        }
        Profile fresh{}, equal{}; QualityReport quality{};
        {
        RESOMATCHA_WORKER_SCOPE(parse);
        if(tag=="GTP3"||tag=="GTP4") { auto slots=load_guided(path,&metadata);fresh=aggregate_guided(slots);
            // With one observation per position the two aggregates are identical.
            if(fresh.observations!=slots.size())equal=aggregate_balanced(slots);
            fresh.metadata=equal.metadata=metadata;quality=diagnose_guided(slots);
        }
        else fresh=load(path);
        }
        auto digest=profile_digest(path.c_str());
        if(pin[0] && digest!=pin)throw std::runtime_error("profile digest mismatch");
        if(!(stamp(path)==before))throw std::runtime_error("profile changed while loading");
        profile_=std::move(fresh); balanced_=std::move(equal); quality_=quality; path_=path; stamp_=before; digest_=digest; valid_=true;++loads_;
        return balanced&&!balanced_.mag.empty()?balanced_:profile_;
    }
    // For an inactive path, verify bytes without reparsing a guided profile.
    // Keep the normal stamp fast path for the currently loaded file.
    ProfileDigest digest_for(const std::string& path) const {
        if(valid_ && path_==path && stamp(path)==stamp_) return digest_;
        return profile_digest(path.c_str());
    }
    const ProfileDigest& digest() const noexcept {return digest_;}
    const QualityReport& quality() const noexcept {return quality_;}
    size_t loads() const noexcept {return loads_;}
};
}
