"""KG²RAG Graph module — refine (clean, annotate, stats)"""
import logging
logger = logging.getLogger("hyuncello_kg.refine")

from .annotator import (
    annotate_graph,
    filter_by_confidence,
    filter_by_origin,
    infer_origin_from_source_id,
    infer_origin_from_entity_id,
    compute_confidence,
    compute_edge_confidence,
)
from .cleaner import clean_graph, semantic_merge, full_clean
from .loader import load_graph, save_graph, get_degree_map, filter_by_degree, get_node, get_neighbors
from .stats import degree_distribution, type_distribution, print_stats
