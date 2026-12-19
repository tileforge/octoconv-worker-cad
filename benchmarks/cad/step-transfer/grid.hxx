#pragma once

#include <Adaptor3d_Surface.hxx>
#include <OSD_ThreadPool.hxx>

#include <array>
#include <optional>

// Only the thread that owns the transfer can start parallel grid passes.
// Other OCCT threads (including the mesher) have no projection pool.
inline thread_local OSD_ThreadPool* gridPool = nullptr;
inline thread_local int gridCalls = 0;
inline thread_local int parallelGrids = 0;

class GridRows {
public:
    GridRows(const Adaptor3d_Surface* surface, int u, int v) : original(surface) {
        if (!gridPool) {
            return;
        }
        ++gridCalls;
        // Avoid scheduling tiny grids. Divide first to avoid an overflowing u*v.
        if (u < 8 || v <= 12000 / u || surface->GetType() != GeomAbs_BSplineSurface) {
            return;
        }
        launcher.emplace(*gridPool, maxThreads);
        if (!launcher->HasThreads()) {
            launcher.reset();
            return;
        }
        // Each adaptor has its own mutable evaluation cache. The underlying
        // B-spline and grid coordinates stay read-only during each pass.
        for (int i = 0; i < launcher->NbThreads(); ++i) {
            copies[i] = original->ShallowCopy();
        }
        ++parallelGrids;
    }

    const Adaptor3d_Surface* surface(int lane) const {
        return launcher ? copies[lane].get() : original;
    }

    // Perform waits for all rows. Finish nodes before reading them for edges,
    // then finish edges before reading them for faces.
    template<class Function>
    void run(int last, const Function& visit) {
        if (launcher) {
            launcher->Perform(1, last + 1, visit);
        } else {
            for (int u = 1; u <= last; ++u) {
                visit(0, u);
            }
        }
    }

private:
    static constexpr int maxThreads = 4;
    const Adaptor3d_Surface* original;
    std::array<occ::handle<Adaptor3d_Surface>, maxThreads> copies;
    std::optional<OSD_ThreadPool::Launcher> launcher;
};
