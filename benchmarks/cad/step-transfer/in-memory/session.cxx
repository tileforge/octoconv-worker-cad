#include "grid.hxx"

// All entry points run on the single Python thread doing the STEP transfer.
// Keep the pool separate from the default one used later for meshing.
static thread_local occ::handle<OSD_ThreadPool> pool;

extern "C" int begin_transfer(int threads) noexcept {
    if (threads < 1 || threads > 4 || !pool.IsNull()) {
        return -1;
    }
    try {
        pool = new OSD_ThreadPool(threads);
        gridCalls = parallelGrids = 0;
        gridPool = pool.get();
        return 0;
    } catch (...) {
        return -1;
    }
}

extern "C" int end_transfer() noexcept {
    gridPool = nullptr;
    if (pool.IsNull() || pool->IsInUse()) {
        return -1;
    }
    try {
        // A completed Launcher job may leave native workers waiting. Join
        // them before handing the shape to code that forks for measurements.
        pool->Init(1);
        pool.Nullify();
        return 0;
    } catch (...) {
        return -1;
    }
}

extern "C" int grid_calls() noexcept { return gridCalls; }
extern "C" int parallel_grids() noexcept { return parallelGrids; }
